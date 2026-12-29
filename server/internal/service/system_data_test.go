package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"apidoc/internal/config"
	"apidoc/internal/database"
	"apidoc/internal/dto"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"
	"apidoc/internal/repository"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newSystemDataFixture 造一个含用户 / 项目 / 分组 / 接口 / 文档 / 环境 / 变量（含 secret）的源库。
func newSystemDataFixture(t *testing.T) (s *Service, ctx context.Context, root, bob *model.UserInfo) {
	t.Helper()
	ctx = context.Background()
	s = newTestService(t)
	root, err := s.InitAdmin(ctx, "root", "root123456")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	bob, err = s.Register(ctx, dto.RegisterReq{Name: "bob", Pwd: "p123456", RePwd: "p123456", Email: "b@e.com"})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	proj, err := s.CreateProject(ctx, root.ID, dto.ProjectCreateReq{Title: "迁移项目", Version: "1.2", Description: "desc"})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	grp, err := s.CreateGroup(ctx, root.ID, root.Type, dto.GroupCreateReq{ProjectID: proj.ID, Title: "目录A"})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	if _, err := s.CreateApi(ctx, root.ID, root.Type, dto.ApiCreateReq{
		ProjectID: proj.ID, GroupID: grp.ID, ApiName: "查询用户", HttpMethodType: "GET", URL: "/users",
	}); err != nil {
		t.Fatalf("CreateApi: %v", err)
	}
	if _, err := s.CreateDoc(ctx, root.ID, root.Type, dto.DocCreateReq{
		ProjectID: proj.ID, Title: "说明文档", Content: "# 你好",
	}); err != nil {
		t.Fatalf("CreateDoc: %v", err)
	}
	env, err := s.CreateVariableEnv(ctx, root.ID, root.Type, dto.VariableEnvReq{ProjectID: proj.ID, Name: "dev"})
	if err != nil {
		t.Fatalf("CreateVariableEnv: %v", err)
	}
	secret := "s3cr3t"
	if _, err := s.CreateVariable(ctx, root.ID, root.Type, dto.VariableReq{
		Scope: model.VarScopeProject, ProjectID: proj.ID, EnvID: env.ID,
		Name: "API_TOKEN", Value: &secret, IsSecret: model.VarSecret,
	}); err != nil {
		t.Fatalf("CreateVariable: %v", err)
	}
	return s, ctx, root, bob
}

// newEmptySystemDataService 造一个空 SQLite 库（迁移完成、无业务数据）的 service，作为迁移目标。
func newEmptySystemDataService(t *testing.T) *Service {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "target.db")
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db handle: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	cfg := &config.Config{}
	cfg.JWT.Secret = "test-secret"
	cfg.JWT.ExpireHours = 1
	return New(repository.New(db, cfg), cfg)
}

// decodePackage 从导出 ZIP 中解析出 manifest（测试辅助）。
func decodePackage(t *testing.T, data []byte) *SystemDataPackage {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != systemDataManifestName {
			continue
		}
		rc, oerr := f.Open()
		if oerr != nil {
			t.Fatalf("open manifest: %v", oerr)
		}
		b, rerr := io.ReadAll(rc)
		_ = rc.Close()
		if rerr != nil {
			t.Fatalf("read manifest: %v", rerr)
		}
		var pkg SystemDataPackage
		if err := json.Unmarshal(b, &pkg); err != nil {
			t.Fatalf("unmarshal manifest: %v", err)
		}
		return &pkg
	}
	t.Fatal("zip 缺少 manifest.json")
	return nil
}

// TestExportImportRoundTrip 导出 → 空库导入 → 数据一致（含敏感字段与主键）。
func TestExportImportRoundTrip(t *testing.T) {
	t.Parallel()
	src, ctx, root, _ := newSystemDataFixture(t)

	data, encrypted, err := src.ExportSystemData(ctx, *root, false)
	if err != nil {
		t.Fatalf("ExportSystemData: %v", err)
	}
	if encrypted {
		t.Fatal("未配置密钥时不应加密")
	}
	pkg := decodePackage(t, data)
	if pkg.Format != SystemDataFormat || pkg.Version != SystemDataVersion {
		t.Fatalf("bad header: %+v", pkg)
	}
	if pkg.Checksum == "" || len(pkg.AppSchemaVersions) == 0 {
		t.Fatalf("缺少 checksum 或迁移版本: %+v", pkg)
	}
	if len(pkg.Tables) == 0 {
		t.Fatal("导出没有任何表")
	}
	ui, ok := pkg.Tables["user_info"]
	if !ok || len(ui.Rows) < 2 {
		t.Fatalf("user_info 应含 root 与 bob: %+v", ui)
	}
	// 敏感字段（口令哈希 / token 密文）必须保留在导出中。
	rawPwd, _ := ui.Rows[0]["pwd"].MarshalJSON()
	if !strings.HasPrefix(string(rawPwd), `"$2`) {
		t.Fatalf("user_info.pwd 应为 bcrypt 哈希原文，got %s", rawPwd)
	}
	if _, ok := pkg.Tables["variable"]; !ok {
		t.Fatal("缺少 variable 表")
	}

	// 目标库为空 → 导入应成功。
	dst := newEmptySystemDataService(t)
	dstRoot, err := dst.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("dst InitAdmin: %v", err)
	}
	// 目标库已有 admin（超管种子），业务表非空：不带 replace 必须被拒。
	if _, ierr := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{Raw: data}); ierr == nil {
		t.Fatal("目标库非空且未指定 replace，应拒绝导入")
	}

	res, err := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{Raw: data, Mode: SystemDataImportModeReplace})
	if err != nil {
		t.Fatalf("ImportSystemData: %v", err)
	}
	if res.ImportedRows == 0 || res.ImportedTables == 0 {
		t.Fatalf("导入结果为空: %+v", res)
	}

	// 新库导出应与源库逐表行数一致。
	out2, _, err := dst.ExportSystemData(ctx, *dstRoot, false)
	if err != nil {
		t.Fatalf("dst ExportSystemData: %v", err)
	}
	pkg2 := decodePackage(t, out2)
	for name, srcTable := range pkg.Tables {
		dstTable, ok := pkg2.Tables[name]
		if !ok {
			t.Fatalf("目标库缺表 %s", name)
		}
		if name == "operation_log" {
			// 导入本身会追加一条审计日志，允许行数增加。
			if len(dstTable.Rows) < len(srcTable.Rows) {
				t.Fatalf("表 %s 行数减少: src=%d dst=%d", name, len(srcTable.Rows), len(dstTable.Rows))
			}
			continue
		}
		if len(srcTable.Rows) != len(dstTable.Rows) {
			t.Fatalf("表 %s 行数不一致: src=%d dst=%d", name, len(srcTable.Rows), len(dstTable.Rows))
		}
	}

	// 导入后自增序列应可用：再建项目/用户不能与已有主键冲突。
	proj, err := dst.CreateProject(ctx, dstRoot.ID, dto.ProjectCreateReq{Title: "导入后新项目"})
	if err != nil {
		t.Fatalf("导入后新建项目失败（自增序列可能未修正）: %v", err)
	}
	if proj.ID <= 1 {
		t.Fatalf("新项目 id 应递增，got %d", proj.ID)
	}
	// 导入的数据可被正常读取。
	rows, err := dst.repo.DB().Table("api").Rows()
	if err != nil {
		t.Fatalf("query api: %v", err)
	}
	_ = rows.Close()
}

// TestExportEncryptedRoundTrip 加密导出 → 缺/错密钥拒绝且不改库 → 正确密钥导入成功。
func TestExportEncryptedRoundTrip(t *testing.T) {
	t.Parallel()
	src, ctx, root, _ := newSystemDataFixture(t)
	src.cfg.Backup.EncryptKey = "unit-test-backup-key"

	enc, encrypted, err := src.ExportSystemData(ctx, *root, true)
	if err != nil {
		t.Fatalf("ExportSystemData(encrypt): %v", err)
	}
	if !encrypted {
		t.Fatal("应标记为加密导出")
	}
	if strings.Contains(string(enc), `"format"`) {
		t.Fatal("加密导出不应包含明文头")
	}

	dst := newEmptySystemDataService(t)
	dstRoot, err := dst.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("dst InitAdmin: %v", err)
	}
	// 无密钥：拒绝。
	if _, err := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{Raw: enc, Mode: SystemDataImportModeReplace}); err == nil {
		t.Fatal("加密包缺少密钥应拒绝")
	}
	// 错误密钥：拒绝。
	if _, err := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{
		Raw: enc, Mode: SystemDataImportModeReplace, Key: "wrong-key",
	}); err == nil {
		t.Fatal("错误密钥应拒绝")
	}
	// 正确密钥：成功。
	res, err := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{
		Raw: enc, Mode: SystemDataImportModeReplace, Key: "unit-test-backup-key",
	})
	if err != nil {
		t.Fatalf("正确密钥导入失败: %v", err)
	}
	if res.ImportedRows == 0 {
		t.Fatalf("导入结果为空: %+v", res)
	}
}

// TestSystemDataPermissions 普通用户 / 普通管理员调用导出与导入均应 403。
func TestSystemDataPermissions(t *testing.T) {
	t.Parallel()
	s, ctx, admin, bob := newSystemDataFixture(t)
	// bob 提为管理员（非超管）。
	if _, err := s.UpdateUser(ctx, *admin, bob.ID, dto.UserUpdateReq{Type: model.UserTypeAdmin}); err != nil {
		t.Fatalf("promote bob: %v", err)
	}
	bob.Type = model.UserTypeAdmin

	if _, _, err := s.ExportSystemData(ctx, *bob, false); !isBizCode(err, errcode.CodeForbidden) {
		t.Fatalf("管理员导出应 403，got %v", err)
	}
	if _, err := s.ImportSystemData(ctx, *bob, IncomingSystemData{Raw: []byte("{}")}); !isBizCode(err, errcode.CodeForbidden) {
		t.Fatalf("管理员导入应 403，got %v", err)
	}
	// 普通用户同理。
	plain, err := s.Register(ctx, dto.RegisterReq{Name: "plain", Pwd: "p123456", RePwd: "p123456", Email: "p@e.com"})
	if err != nil {
		t.Fatalf("Register plain: %v", err)
	}
	if _, _, err := s.ExportSystemData(ctx, *plain, false); !isBizCode(err, errcode.CodeForbidden) {
		t.Fatalf("普通用户导出应 403，got %v", err)
	}
}

// isBizCode 判断错误是否为指定业务码的 *BizError。
func isBizCode(err error, code int) bool {
	be, ok := err.(*BizError)
	return ok && be.Code == code
}

// TestSystemDataCompatibility 未知表/未知列忽略、缺列走默认值、checksum 被篡改拒绝、版本过高拒绝。
func TestSystemDataCompatibility(t *testing.T) {
	t.Parallel()
	src, ctx, root, _ := newSystemDataFixture(t)
	data, _, err := src.ExportSystemData(ctx, *root, false)
	if err != nil {
		t.Fatalf("ExportSystemData: %v", err)
	}
	pkg := decodePackage(t, data)

	// 构造兼容性数据包：未知表、未知列、缺失列。
	modified := *pkg
	modified.Tables = map[string]SystemTable{}
	for k, v := range pkg.Tables {
		modified.Tables[k] = v
	}
	func() {
		st := modified.Tables["project"]
		// 未知列（同时出现在列清单与行内，模拟新版本字段）
		st.Columns = append(st.Columns, "future_column")
		for i := range st.Rows {
			st.Rows[i]["future_column"] = json.RawMessage(`"x"`)
		}
		// 缺失列：从所有行删掉 description
		for i := range st.Rows {
			delete(st.Rows[i], "description")
		}
		modified.Tables["project"] = st
	}()
	modified.Tables["future_table"] = SystemTable{Columns: []string{"id"}, Rows: []map[string]json.RawMessage{{"id": json.RawMessage(`1`)}}}
	sum, err := systemDataChecksum(modified.Tables)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	modified.Checksum = sum
	raw := mustZipPackage(t, &modified)

	dst := newEmptySystemDataService(t)
	dstRoot, err := dst.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("dst InitAdmin: %v", err)
	}
	res, err := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{Raw: raw, Mode: SystemDataImportModeReplace})
	if err != nil {
		t.Fatalf("兼容包导入应成功: %v", err)
	}
	if len(res.SkippedTables) == 0 || res.SkippedTables[0] != "future_table" {
		t.Fatalf("未知表应被跳过并记录: %+v", res.SkippedTables)
	}
	foundSkippedCol := false
	for _, c := range res.SkippedColumns {
		if c == "project.future_column" {
			foundSkippedCol = true
		}
	}
	if !foundSkippedCol {
		t.Fatalf("未知列应被跳过并记录: %+v", res.SkippedColumns)
	}

	// checksum 被篡改：拒绝。
	tampered := *pkg
	tampered.Checksum = "deadbeef"
	traw := mustZipPackage(t, &tampered)
	dst2 := newEmptySystemDataService(t)
	dst2Root, err := dst2.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("dst2 InitAdmin: %v", err)
	}
	if _, err := dst2.ImportSystemData(ctx, *dst2Root, IncomingSystemData{Raw: traw, Mode: SystemDataImportModeReplace}); !isBizCode(err, errcode.CodeParamError) {
		t.Fatalf("checksum 不匹配应拒绝，got %v", err)
	}

	// 版本过高 / format 不符 / 非法 JSON：拒绝。
	badVersion := *pkg
	badVersion.Version = SystemDataVersion + 99
	braw := mustZipPackage(t, &badVersion)
	if _, err := dst2.ImportSystemData(ctx, *dst2Root, IncomingSystemData{Raw: braw}); !isBizCode(err, errcode.CodeParamError) {
		t.Fatalf("过高版本应拒绝，got %v", err)
	}
	if _, err := dst2.ImportSystemData(ctx, *dst2Root, IncomingSystemData{Raw: []byte(`{"format":"nope"}`)}); !isBizCode(err, errcode.CodeParamError) {
		t.Fatalf("format 不符应拒绝，got %v", err)
	}
	if _, err := dst2.ImportSystemData(ctx, *dst2Root, IncomingSystemData{Raw: []byte(`{not-json`)}); !isBizCode(err, errcode.CodeParamError) {
		t.Fatalf("非法 JSON 应拒绝，got %v", err)
	}
}

// mustZipPackage 把数据包打成 ZIP（manifest.json），用于构造测试包。
func mustZipPackage(t *testing.T, pkg *SystemDataPackage) []byte {
	t.Helper()
	b, err := json.Marshal(pkg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(systemDataManifestName)
	if err != nil {
		t.Fatalf("create manifest: %v", err)
	}
	if _, err := w.Write(b); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// TestSystemDataFilesRoundTrip 资源文件（uploads/）随数据包导出/导入：
// 文件内容按 manifest 清单与校验和落盘，篡改的文件会被跳过并记告警。
func TestSystemDataFilesRoundTrip(t *testing.T) {
	t.Parallel()
	src, ctx, root, _ := newSystemDataFixture(t)
	// 造上传目录并写入一个被 file 表登记的资源。
	uploadDir := filepath.Join(t.TempDir(), "uploads")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		t.Fatalf("mkdir uploads: %v", err)
	}
	content := []byte("hello-upload-bytes")
	if err := os.WriteFile(filepath.Join(uploadDir, "abc.png"), content, 0o644); err != nil {
		t.Fatalf("write upload: %v", err)
	}
	if _, err := src.SaveFileWithHash(ctx, "a.png", "/uploads/abc.png", sha256Hex(content), "image/png", int64(len(content))); err != nil {
		t.Fatalf("SaveFileWithHash: %v", err)
	}
	src.cfg.Upload.Dir = uploadDir

	data, _, err := src.ExportSystemData(ctx, *root, false)
	if err != nil {
		t.Fatalf("ExportSystemData: %v", err)
	}
	pkg := decodePackage(t, data)
	if len(pkg.Files) != 1 || pkg.Files[0].Name != "abc.png" {
		t.Fatalf("导出清单应含 abc.png: %+v", pkg.Files)
	}
	if pkg.Files[0].SHA256 != sha256Hex(content) {
		t.Fatalf("文件校验和错误: %+v", pkg.Files[0])
	}

	// 目标库：新上传目录。
	dst := newEmptySystemDataService(t)
	dstRoot, err := dst.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("dst InitAdmin: %v", err)
	}
	dstUpload := filepath.Join(t.TempDir(), "uploads")
	dst.cfg.Upload.Dir = dstUpload
	res, err := dst.ImportSystemData(ctx, *dstRoot, IncomingSystemData{Raw: data, Mode: SystemDataImportModeReplace})
	if err != nil {
		t.Fatalf("ImportSystemData: %v", err)
	}
	if res.ImportedFiles != 1 {
		t.Fatalf("应导入 1 个资源文件: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(dstUpload, "abc.png"))
	if err != nil {
		t.Fatalf("目标上传目录应写入 abc.png: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("导入内容不一致: %q", got)
	}

	// 篡改 ZIP 内资源内容（保持 manifest 不变）：导入应跳过该文件并告警，不影响 DB 导入。
	// 重新打一个 ZIP，把 files/abc.png 的内容改掉。
	badZip := rezipWithFileContent(t, data, "abc.png", []byte("tampered"))
	dst2 := newEmptySystemDataService(t)
	dst2Root, err := dst2.InitAdmin(ctx, "admin", "admin123")
	if err != nil {
		t.Fatalf("dst2 InitAdmin: %v", err)
	}
	dst2Upload := filepath.Join(t.TempDir(), "uploads")
	dst2.cfg.Upload.Dir = dst2Upload
	res2, err := dst2.ImportSystemData(ctx, *dst2Root, IncomingSystemData{Raw: badZip, Mode: SystemDataImportModeReplace})
	if err != nil {
		t.Fatalf("篡改资源文件的包仍应完成 DB 导入: %v", err)
	}
	if res2.ImportedFiles != 0 {
		t.Fatalf("篡改文件不应写入上传目录: %+v", res2)
	}
	if len(res2.SkippedFiles) == 0 {
		t.Fatalf("应记录被跳过的文件: %+v", res2)
	}
	if _, err := os.Stat(filepath.Join(dst2Upload, "abc.png")); err == nil {
		t.Fatal("篡改文件不应落盘")
	}
}

// rezipWithFileContent 复制原 ZIP，仅替换 files/ 下指定文件的内容（用于构造篡改用例）。
func rezipWithFileContent(t *testing.T, zipData []byte, fileName string, newContent []byte) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		body := make([]byte, 0)
		if f.Name != "" {
			rc, oerr := f.Open()
			if oerr != nil {
				t.Fatalf("open %s: %v", f.Name, oerr)
			}
			body, _ = io.ReadAll(rc)
			_ = rc.Close()
		}
		if f.Name == systemDataFilesPrefix+fileName {
			body = newContent
		}
		w, cerr := zw.Create(f.Name)
		if cerr != nil {
			t.Fatalf("create %s: %v", f.Name, cerr)
		}
		if _, werr := w.Write(body); werr != nil {
			t.Fatalf("write %s: %v", f.Name, werr)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}
