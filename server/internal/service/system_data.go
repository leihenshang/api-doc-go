package service

// 系统数据导出 / 导入（超管专属）：带版本头的 JSON 逻辑数据包，用于备份与 SQLite ↔ PostgreSQL 迁移。
//
// 设计要点：
//   - 行是「列名 → 值」的 JSON 对象，不含位置依赖：目标端多出的列忽略、缺失列走模型/库默认值，
//     从而兼容未来的字段新增/删除；
//   - 导出覆盖全部业务表（含软删行、含凭据密文），不导出 schema_migrations（目标库启动时自行迁移建表）；
//   - 导出全程在单个只读事务内完成，保证跨表一致性；checksum 绑定 tables 内容，导入先校验再落库；
//   - 可选复用 BACKUP_ENCRYPT_KEY 的 AES-256-GCM 容器加密（与内置备份同一格式），无密钥时保持明文。

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"apidoc/internal/database"
	"apidoc/internal/job"
	"apidoc/internal/model"
	"apidoc/internal/pkg/errcode"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

const (
	// SystemDataFormat 系统数据包的 format 标识（与集合包 api-doc-go/collection 区分）。
	SystemDataFormat = "api-doc-go/system-data"
	// SystemDataVersion 当前服务端支持的最高数据包版本（v2 起为 ZIP：manifest.json + files/*）。
	SystemDataVersion = 2
	// systemDataManifestName ZIP 包内 manifest 文件名。
	systemDataManifestName = "manifest.json"
	// systemDataFilesPrefix ZIP 包内资源文件目录前缀。
	systemDataFilesPrefix = "files/"
	// systemDataMaxFiles ZIP 包内资源文件数量上限（防压缩炸弹）。
	systemDataMaxFiles = 10000
	// systemDataMaxZipBytes ZIP 解压后总字节上限（防压缩炸弹）。
	systemDataMaxZipBytes = 2 << 30 // 2GB
	// SystemDataImportModeReplace 先清空目标业务表再导入；空字符串/append 要求目标库业务表为空。
	SystemDataImportModeReplace = "replace"
)

// SystemDataPackage 系统数据包（JSON 根结构）。
type SystemDataPackage struct {
	Format            string                 `json:"format"`
	Version           int                    `json:"version"`
	AppSchemaVersions []int                  `json:"app_schema_versions,omitempty"`
	ExportedAt        string                 `json:"exported_at"`
	SourceDriver      string                 `json:"source_driver"`
	Encrypted         bool                   `json:"encrypted"`
	Warnings          []string               `json:"warnings,omitempty"`
	Checksum          string                 `json:"checksum"`
	Tables            map[string]SystemTable `json:"tables"`
	// Files 资源文件清单（ZIP 包内 files/<name> 对应的元数据）；v1 JSON 包无此字段。
	Files []SystemFileMeta `json:"files,omitempty"`
}

// SystemFileMeta 资源文件（上传目录内文件）的元数据。
type SystemFileMeta struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// SystemTable 一张表的列清单与行数据（每行是 列名 → JSON 值）。
type SystemTable struct {
	Columns []string                     `json:"columns"`
	Rows    []map[string]json.RawMessage `json:"rows"`
}

// SystemDataImportResult 导入结果统计与兼容性告警。
type SystemDataImportResult struct {
	ImportedTables int      `json:"imported_tables"`
	ImportedRows   int64    `json:"imported_rows"`
	ClearedTables  int      `json:"cleared_tables"`
	SkippedTables  []string `json:"skipped_tables"`
	SkippedColumns []string `json:"skipped_columns"`
	Warnings       []string `json:"warnings"`
	// ImportedFiles 写入上传目录的资源文件数；SkippedFiles 因缺失/校验失败等未写入的文件。
	ImportedFiles int      `json:"imported_files"`
	SkippedFiles  []string `json:"skipped_files"`
}

// IncomingSystemData 导入入参。
type IncomingSystemData struct {
	// Raw 上传的文件内容（明文 JSON 或 .enc 加密容器）。
	Raw []byte
	// Mode 导入模式：""（要求目标库业务表为空）或 "replace"（先清空再导入）。
	Mode string
	// Key 加密包的密钥；为空时回落 cfg.Backup.EncryptKey。
	Key string
}

// ExportSystemData 导出全量系统数据（超管）：ZIP 容器（manifest.json + files/<name>）。
// encrypt 为 true 时用 BACKUP_ENCRYPT_KEY 对 ZIP 字节加密（.zip.enc）。
func (s *Service) ExportSystemData(ctx context.Context, operator model.UserInfo, encrypt bool) (data []byte, encrypted bool, err error) {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return nil, false, err
	}
	pkg, files, err := s.buildSystemDataPackage(ctx)
	if err != nil {
		return nil, false, err
	}
	zipBytes, err := buildSystemDataZip(pkg, files)
	if err != nil {
		return nil, false, err
	}
	key := strings.TrimSpace(s.cfg.Backup.EncryptKey)
	if encrypt && key == "" {
		return nil, false, newBiz(errcode.CodeParamError, "未配置 BACKUP_ENCRYPT_KEY，无法加密导出")
	}
	if encrypt {
		enc, eerr := job.EncryptBytes(zipBytes, key)
		if eerr != nil {
			return nil, false, wrapBiz(errcode.CodeFailed, eerr, "系统数据加密失败")
		}
		s.recordOp(ctx, 0, operator.ID, 0, model.LogObjectSystem, "export", "导出加密系统数据")
		return enc, true, nil
	}
	s.recordOp(ctx, 0, operator.ID, 0, model.LogObjectSystem, "export", "导出系统数据")
	return zipBytes, false, nil
}

// buildSystemDataZip 把数据包与资源文件打成 ZIP（manifest.json + files/<name>）。
func buildSystemDataZip(pkg *SystemDataPackage, files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	manifest, err := json.Marshal(pkg)
	if err != nil {
		return nil, wrapBiz(errcode.CodeFailed, err, "数据包序列化失败")
	}
	mw, err := zw.Create(systemDataManifestName)
	if err != nil {
		return nil, wrapBiz(errcode.CodeFailed, err, "写入 ZIP 失败")
	}
	if _, err := mw.Write(manifest); err != nil {
		return nil, wrapBiz(errcode.CodeFailed, err, "写入 ZIP 失败")
	}
	// 按文件名排序，保证输出稳定。
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		w, werr := zw.Create(systemDataFilesPrefix + n)
		if werr != nil {
			return nil, wrapBiz(errcode.CodeFailed, werr, "写入 ZIP 失败")
		}
		if _, werr := w.Write(files[n]); werr != nil {
			return nil, wrapBiz(errcode.CodeFailed, werr, "写入 ZIP 失败")
		}
	}
	if err := zw.Close(); err != nil {
		return nil, wrapBiz(errcode.CodeFailed, err, "写入 ZIP 失败")
	}
	return buf.Bytes(), nil
}

// exportUploadFiles 读取上传目录中 file 表登记的文件，返回 name → 内容与元数据。
// 缺失文件跳过并记告警（不阻断导出）；按 UPLOAD_DIR 下 basename 读取，防路径穿越。
func (s *Service) exportUploadFiles(pkg *SystemDataPackage) (map[string][]byte, []string, error) {
	files := map[string][]byte{}
	warnings := []string{}
	ft, ok := pkg.Tables["file"]
	if !ok {
		return files, warnings, nil
	}
	uploadDir := strings.TrimSpace(s.cfg.Upload.Dir)
	if uploadDir == "" {
		uploadDir = "data/uploads"
	}
	seen := map[string]bool{}
	for _, row := range ft.Rows {
		rawPath, ok := row["path"]
		if !ok {
			continue
		}
		var p string
		if err := json.Unmarshal(rawPath, &p); err != nil {
			continue
		}
		name := safeUploadName(p)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		data, err := os.ReadFile(filepath.Join(uploadDir, name))
		if err != nil {
			warnings = append(warnings, "资源文件缺失，已跳过："+name)
			continue
		}
		files[name] = data
		pkg.Files = append(pkg.Files, SystemFileMeta{
			Name:   name,
			Size:   int64(len(data)),
			SHA256: sha256Hex(data),
		})
	}
	sort.Slice(pkg.Files, func(i, j int) bool { return pkg.Files[i].Name < pkg.Files[j].Name })
	return files, warnings, nil
}

// safeUploadName 从 /uploads/<name> 或相对路径中取安全的文件名（仅 basename，拒绝 .. / 分隔符）。
func safeUploadName(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.TrimPrefix(p, "/uploads/")
	p = strings.TrimPrefix(p, "uploads/")
	base := filepath.Base(filepath.FromSlash(p))
	if base == "." || base == ".." || base == "" || strings.ContainsAny(base, `/\`) {
		return ""
	}
	return base
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// unzipSystemData 解开 ZIP 容器，返回 manifest 与 files/<name> 内容。
// 安全校验：拒绝非 files/ 与 manifest.json 的条目、拒绝 .. 路径、限制条目数与解压总量（防 Zip Slip / 压缩炸弹）。
func unzipSystemData(raw []byte) (*SystemDataPackage, map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, newBiz(errcode.CodeParamError, "数据包不是有效的 ZIP：%v", err)
	}
	var manifest []byte
	files := map[string][]byte{}
	var total int64
	entries := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		entries++
		if entries > systemDataMaxFiles {
			return nil, nil, newBiz(errcode.CodeParamError, "数据包条目过多（超过 %d）", systemDataMaxFiles)
		}
		name := f.Name
		if name == systemDataManifestName {
			rc, rerr := f.Open()
			if rerr != nil {
				return nil, nil, newBiz(errcode.CodeParamError, "读取 ZIP 条目失败：%v", rerr)
			}
			b, rerr := io.ReadAll(io.LimitReader(rc, 64<<20))
			_ = rc.Close()
			if rerr != nil {
				return nil, nil, newBiz(errcode.CodeParamError, "读取 manifest 失败：%v", rerr)
			}
			manifest = b
			continue
		}
		if !strings.HasPrefix(name, systemDataFilesPrefix) {
			// 未知条目忽略（兼容未来扩展）。
			continue
		}
		base := name[len(systemDataFilesPrefix):]
		if base == "" || strings.Contains(base, "/") || strings.ContainsRune(base, 92) || base == "." || base == ".." {
			// 拒绝子目录/穿越路径（Zip Slip）。
			return nil, nil, newBiz(errcode.CodeParamError, "数据包含非法文件路径：%q", name)
		}
		rc, rerr := f.Open()
		if rerr != nil {
			return nil, nil, newBiz(errcode.CodeParamError, "读取 ZIP 条目失败：%v", rerr)
		}
		b, rerr := readLimited(rc, systemDataMaxZipBytes-total)
		_ = rc.Close()
		if rerr != nil {
			return nil, nil, rerr
		}
		total += int64(len(b))
		files[base] = b
	}
	if len(manifest) == 0 {
		return nil, nil, newBiz(errcode.CodeParamError, "数据包缺少 %s", systemDataManifestName)
	}
	pkg, err := decodeSystemData(manifest)
	if err != nil {
		return nil, nil, err
	}
	return pkg, files, nil
}

// readLimited 读取至多 limit 字节；超出则视为数据包过大拒绝（防解压炸弹）。
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, newBiz(errcode.CodeParamError, "数据包解压后过大")
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, newBiz(errcode.CodeParamError, "读取 ZIP 条目失败：%v", err)
	}
	if int64(len(b)) > limit {
		return nil, newBiz(errcode.CodeParamError, "数据包解压后过大（上限 %d 字节）", systemDataMaxZipBytes)
	}
	return b, nil
}

// buildSystemDataPackage 在单个只读事务内读取全部业务表与资源文件，组装数据包。
func (s *Service) buildSystemDataPackage(ctx context.Context) (*SystemDataPackage, map[string][]byte, error) {
	db := s.repo.DB()
	if db == nil {
		return nil, nil, newBiz(errcode.CodeFailed, "数据库连接不可用")
	}
	pkg := &SystemDataPackage{
		Format:       SystemDataFormat,
		Version:      SystemDataVersion,
		ExportedAt:   time.Now().UTC().Format(time.RFC3339Nano),
		SourceDriver: s.cfg.DB.Driver,
		Tables:       map[string]SystemTable{},
	}
	if pkg.SourceDriver == "" {
		pkg.SourceDriver = "sqlite"
	}
	versions, err := appliedSchemaVersions(ctx, db)
	if err != nil {
		return nil, nil, wrapBiz(errcode.CodeFailed, err, "读取迁移版本失败")
	}
	pkg.AppSchemaVersions = versions

	// 模型 schema：用于把时间/布尔等方言相关类型归一化为跨库一致的 JSON 值。
	schemas := map[string]*schema.Schema{}
	for _, e := range database.SystemDataEntities() {
		sch, serr := parseEntitySchema(db, e)
		if serr != nil {
			return nil, nil, wrapBiz(errcode.CodeFailed, serr, "解析模型 schema 失败")
		}
		if sch != nil {
			schemas[sch.Table] = sch
		}
	}

	// 在单个只读事务内导出：PostgreSQL 用 REPEATABLE READ 只读快照；SQLite 用读事务。
	tx := beginExportTx(db.WithContext(ctx))
	if tx.Error != nil {
		return nil, nil, wrapBiz(errcode.CodeFailed, tx.Error, "开启导出事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	for _, table := range database.SystemDataTables() {
		st, terr := readSystemTable(tx, table, schemas[table])
		if terr != nil {
			return nil, nil, wrapBiz(errcode.CodeFailed, terr, "读取表 %s 失败", table)
		}
		pkg.Tables[table] = st
	}
	if err := tx.Commit().Error; err != nil {
		return nil, nil, wrapBiz(errcode.CodeFailed, err, "提交导出事务失败")
	}
	files, warns, err := s.exportUploadFiles(pkg)
	if err != nil {
		return nil, nil, err
	}
	if len(warns) > 0 {
		// 导出阶段告警不阻断，但记录到导出结果（导入侧也可感知）：
		// 资源缺失会体现在 manifest.files 少于 file 表记录。
		pkg.Warnings = warns
	}
	sum, err := systemDataChecksum(pkg.Tables)
	if err != nil {
		return nil, nil, wrapBiz(errcode.CodeFailed, err, "计算校验和失败")
	}
	pkg.Checksum = sum
	return pkg, files, nil
}

// appliedSchemaVersions 返回当前库已应用的迁移版本号（未启用版本表时返回 nil）。
func appliedSchemaVersions(ctx context.Context, db *gorm.DB) ([]int, error) {
	var versions []int
	if err := db.WithContext(ctx).Table("schema_migrations").Order("version").Pluck("version", &versions).Error; err != nil {
		// schema_migrations 在部分测试库可能不存在：不视为错误，返回空。
		return nil, nil
	}
	return versions, nil
}

// beginExportTx 开启导出事务：PostgreSQL 使用可重复读只读快照，SQLite 使用普通事务。
func beginExportTx(db *gorm.DB) *gorm.DB {
	if db.Dialector != nil && db.Dialector.Name() == "postgres" {
		return db.Begin(&sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	}
	return db.Begin()
}

// readSystemTable 读取整张表的全部行（含软删行），并按目标模型 schema 归一化值。
func readSystemTable(tx *gorm.DB, table string, sch *schema.Schema) (SystemTable, error) {
	rows, err := tx.Raw("SELECT * FROM " + quoteSystemIdentifier(table)).Rows()
	if err != nil {
		return SystemTable{}, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return SystemTable{}, err
	}
	out := SystemTable{Columns: cols, Rows: []map[string]json.RawMessage{}}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return SystemTable{}, err
		}
		row := make(map[string]json.RawMessage, len(cols))
		for i, c := range cols {
			var fld *schema.Field
			if sch != nil {
				fld = sch.FieldsByDBName[c]
			}
			raw, merr := json.Marshal(normalizeSystemValue(vals[i], fld))
			if merr != nil {
				return SystemTable{}, merr
			}
			row[c] = raw
		}
		out.Rows = append(out.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return SystemTable{}, err
	}
	return out, nil
}

// normalizeSystemValue 把数据库驱动的返回值归一化为可直接 JSON 序列化的值：
// 时间统一 RFC3339Nano 字符串（含 SQLite 文本时间）、布尔统一 true/false、[]byte 转字符串。
// fld 为模型字段（可能为 nil，表示未知列）。
func normalizeSystemValue(v any, fld *schema.Field) any {
	if v == nil {
		return nil
	}
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	if fld != nil {
		ft := fld.FieldType
		if ft.Kind().String() == "ptr" {
			ft = ft.Elem()
		}
		if ft.PkgPath() == "time" && ft.Name() == "Time" {
			if t, ok := v.(time.Time); ok {
				return t.UTC().Format(time.RFC3339Nano)
			}
			if sv, ok := v.(string); ok {
				if t, ok := parseSystemTime(sv); ok {
					return t.UTC().Format(time.RFC3339Nano)
				}
				return sv
			}
			return v
		}
		if ft.Kind().String() == "bool" || fld.DataType == "boolean" {
			switch x := v.(type) {
			case bool:
				return x
			case int64:
				return x != 0
			case int:
				return x != 0
			case float64:
				return x != 0
			}
		}
	}
	if t, ok := v.(time.Time); ok {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return v
}

// parseSystemTime 尝试解析多种常见时间文本格式（SQLite 文本时间 / RFC3339）。
func parseSystemTime(sv string) (time.Time, bool) {
	sv = strings.TrimSpace(sv)
	if sv == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, sv); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// systemDataChecksum 对 tables 的规范化 JSON（encoding/json 对 map 键自动排序）求 sha256。
func systemDataChecksum(tables map[string]SystemTable) (string, error) {
	b, err := json.Marshal(tables)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ImportSystemData 导入系统数据包（超管）。目标库为空或 mode=replace 才允许；整个过程单事务，失败全回滚。
func (s *Service) ImportSystemData(ctx context.Context, operator model.UserInfo, in IncomingSystemData) (*SystemDataImportResult, error) {
	if err := s.ensureSuperuser(operator.Type); err != nil {
		return nil, err
	}
	if len(in.Raw) == 0 {
		return nil, newBiz(errcode.CodeParamError, "导入内容为空")
	}
	raw := in.Raw
	key := strings.TrimSpace(in.Key)
	if key == "" {
		key = strings.TrimSpace(s.cfg.Backup.EncryptKey)
	}
	if job.IsEncryptedBytes(raw) {
		if key == "" {
			return nil, newBiz(errcode.CodeParamError, "数据包已加密，请提供 BACKUP_ENCRYPT_KEY 或输入密钥")
		}
		plain, derr := job.DecryptBytes(raw, key)
		if derr != nil {
			return nil, newBiz(errcode.CodeFailed, "解密失败：密钥错误或数据包已损坏")
		}
		raw = plain
	}
	var pkg *SystemDataPackage
	var files map[string][]byte
	if isZipPackage(raw) {
		var zerr error
		pkg, files, zerr = unzipSystemData(raw)
		if zerr != nil {
			return nil, zerr
		}
	} else {
		// 兼容旧版明文 JSON 数据包（v1，无资源文件）。
		var derr error
		pkg, derr = decodeSystemData(raw)
		if derr != nil {
			return nil, derr
		}
	}
	files, res0 := verifySystemFiles(pkg, files)
	replace := strings.EqualFold(strings.TrimSpace(in.Mode), SystemDataImportModeReplace)
	res, err := s.applySystemData(ctx, operator, pkg, replace)
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		n, warns := s.writeSystemUploadFiles(files)
		res.ImportedFiles = n
		res.SkippedFiles = append(res.SkippedFiles, res0.skipped...)
		res.Warnings = append(res.Warnings, res0.warnings...)
		res.Warnings = append(res.Warnings, warns...)
	} else {
		res.SkippedFiles = append(res.SkippedFiles, res0.skipped...)
		res.Warnings = append(res.Warnings, res0.warnings...)
	}
	s.recordOp(ctx, 0, operator.ID, 0, model.LogObjectSystem, "import",
		fmt.Sprintf("导入系统数据（%d 表 / %d 行 / %d 文件）", res.ImportedTables, res.ImportedRows, res.ImportedFiles))
	return res, nil
}

// isZipPackage 判断字节流是否为 ZIP（PK\x03\x04）。
func isZipPackage(b []byte) bool {
	return len(b) >= 4 && b[0] == 'P' && b[1] == 'K' && b[2] == 3 && b[3] == 4
}

// systemFileIssue 校验资源文件的结果（缺文件/哈希不符记告警，不阻断）。
type systemFileIssue struct {
	skipped  []string
	warnings []string
}

// verifySystemFiles 校验 ZIP 内资源文件与 manifest.files 的 sha256/大小是否一致；
// 哈希不符或清单缺失的文件会被剔除并记录告警（避免把损坏/篡改的资源写入上传目录）。
func verifySystemFiles(pkg *SystemDataPackage, files map[string][]byte) (map[string][]byte, systemFileIssue) {
	issue := systemFileIssue{}
	meta := map[string]SystemFileMeta{}
	for _, m := range pkg.Files {
		meta[m.Name] = m
	}
	out := map[string][]byte{}
	for name, data := range files {
		m, ok := meta[name]
		if !ok {
			// ZIP 里有但清单没声明：忽略，按未知资源处理。
			issue.skipped = append(issue.skipped, name)
			issue.warnings = append(issue.warnings, "资源文件未在清单中声明，已跳过："+name)
			continue
		}
		if m.Size >= 0 && int64(len(data)) != m.Size {
			issue.skipped = append(issue.skipped, name)
			issue.warnings = append(issue.warnings, "资源文件大小与清单不一致，已跳过："+name)
			continue
		}
		if m.SHA256 != "" && sha256Hex(data) != m.SHA256 {
			issue.skipped = append(issue.skipped, name)
			issue.warnings = append(issue.warnings, "资源文件校验和不一致，已跳过："+name)
			continue
		}
		out[name] = data
	}
	// 清单声明但 ZIP 内缺失的文件：记告警。
	for _, m := range pkg.Files {
		if _, ok := files[m.Name]; !ok {
			issue.skipped = append(issue.skipped, m.Name)
			issue.warnings = append(issue.warnings, "清单声明的资源文件在压缩包中缺失："+m.Name)
		}
	}
	sort.Strings(issue.skipped)
	sort.Strings(issue.warnings)
	return out, issue
}

// writeSystemUploadFiles 把资源文件写入上传目录（先写临时文件再原子改名，0600/0644）。
// 返回写入数量与告警；单个失败不阻断其余文件。
func (s *Service) writeSystemUploadFiles(files map[string][]byte) (int, []string) {
	uploadDir := strings.TrimSpace(s.cfg.Upload.Dir)
	if uploadDir == "" {
		uploadDir = "data/uploads"
	}
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		return 0, []string{"创建上传目录失败：" + err.Error()}
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	written := 0
	warns := []string{}
	for _, name := range names {
		base := safeUploadName(name)
		if base == "" || base != name {
			warns = append(warns, "资源文件名非法，已跳过："+name)
			continue
		}
		dst := filepath.Join(uploadDir, base)
		tmp := dst + ".import.tmp"
		if err := os.WriteFile(tmp, files[name], 0o644); err != nil {
			warns = append(warns, "写入资源文件失败："+name+"（"+err.Error()+"）")
			continue
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			warns = append(warns, "落盘资源文件失败："+name+"（"+err.Error()+"）")
			continue
		}
		written++
	}
	return written, warns
}

// decodeSystemData 解析并校验系统数据包：format、version、checksum。
func decodeSystemData(raw []byte) (*SystemDataPackage, error) {
	var pkg SystemDataPackage
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return nil, newBiz(errcode.CodeParamError, "数据包解析失败：%v", err)
	}
	if pkg.Format != SystemDataFormat {
		return nil, newBiz(errcode.CodeParamError, "不是 api-doc-go 系统数据包（format=%q）", pkg.Format)
	}
	if pkg.Version < 1 || pkg.Version > SystemDataVersion {
		return nil, newBiz(errcode.CodeParamError, "数据包版本 %d 不受支持（服务端最高支持 %d）", pkg.Version, SystemDataVersion)
	}
	if pkg.Checksum != "" {
		sum, err := systemDataChecksum(pkg.Tables)
		if err != nil {
			return nil, newBiz(errcode.CodeParamError, "数据包校验失败：%v", err)
		}
		if sum != pkg.Checksum {
			return nil, newBiz(errcode.CodeParamError, "数据包校验失败：内容与 checksum 不一致，文件可能被修改或损坏")
		}
	}
	return &pkg, nil
}

// applySystemData 在单事务内执行：可选清空 → 逐表插入 → 修正自增序列。
func (s *Service) applySystemData(ctx context.Context, operator model.UserInfo, pkg *SystemDataPackage, replace bool) (*SystemDataImportResult, error) {
	res := &SystemDataImportResult{SkippedTables: []string{}, SkippedColumns: []string{}, Warnings: []string{}}
	db := s.repo.DB()
	if db == nil {
		return nil, newBiz(errcode.CodeFailed, "数据库连接不可用")
	}
	// 构建模型 schema 表，用于按目标端模型转换值类型、识别列。
	known := map[string]*schema.Schema{}
	for _, e := range database.SystemDataEntities() {
		sch, err := parseEntitySchema(db, e)
		if err != nil {
			return nil, wrapBiz(errcode.CodeFailed, err, "解析模型 schema 失败")
		}
		if sch != nil {
			known[sch.Table] = sch
		}
	}

	// 只处理白名单表；未知表忽略并记录告警。
	incomingTables := make([]string, 0, len(pkg.Tables))
	for t := range pkg.Tables {
		if _, ok := known[t]; ok {
			incomingTables = append(incomingTables, t)
		} else {
			res.SkippedTables = append(res.SkippedTables, t)
		}
	}
	sort.Strings(incomingTables)

	tx := db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return nil, wrapBiz(errcode.CodeFailed, tx.Error, "开启导入事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	if !replace {
		for _, t := range incomingTables {
			var n int64
			if err := tx.Table(known[t].Table).Count(&n).Error; err != nil {
				return nil, wrapBiz(errcode.CodeFailed, err, "检查目标表 %s 失败", t)
			}
			if n > 0 {
				return nil, newBiz(errcode.CodeParamError, "目标库已有数据（表 %s 内有 %d 行），请确认使用「清空并覆盖」模式", t, n)
			}
		}
	} else {
		for _, t := range incomingTables {
			if err := tx.Exec("DELETE FROM " + quoteSystemIdentifier(t)).Error; err != nil {
				return nil, wrapBiz(errcode.CodeFailed, err, "清空目标表 %s 失败", t)
			}
			res.ClearedTables++
		}
	}

	for _, t := range incomingTables {
		st := pkg.Tables[t]
		sch := known[t]
		cols, skipped := systemColumnsForSchema(sch, st)
		for _, c := range skipped {
			res.SkippedColumns = append(res.SkippedColumns, t+"."+c)
		}
		if len(cols) == 0 || len(st.Rows) == 0 {
			continue
		}
		for _, row := range st.Rows {
			if err := insertSystemRow(tx, s.cfg.DB.Driver, sch, t, cols, row); err != nil {
				return nil, err
			}
			res.ImportedRows++
		}
		res.ImportedTables++
	}

	if err := fixAutoIncrementSequences(tx, s.cfg.DB.Driver, incomingTables); err != nil {
		return nil, err
	}
	if err := tx.Commit().Error; err != nil {
		return nil, wrapBiz(errcode.CodeFailed, err, "提交导入事务失败")
	}
	return res, nil
}

// parseEntitySchema 用 GORM 解析实体 schema（表名、列与类型）。
func parseEntitySchema(db *gorm.DB, entity any) (*schema.Schema, error) {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(entity); err != nil {
		return nil, err
	}
	return stmt.Schema, nil
}

// systemColumnsForSchema 返回数据包中列名在目标模型 schema 中存在且合法的列，以及被跳过的列。
// 列集合取「声明的 columns」与「各行出现的键」的并集，兼容未来版本只在行内新增字段的情况。
func systemColumnsForSchema(sch *schema.Schema, st SystemTable) (use []string, skipped []string) {
	seen := map[string]bool{}
	add := func(c string) {
		if seen[c] {
			return
		}
		seen[c] = true
		if _, ok := sch.FieldsByDBName[c]; ok {
			use = append(use, c)
		} else {
			skipped = append(skipped, c)
		}
	}
	for _, c := range st.Columns {
		add(c)
	}
	for _, row := range st.Rows {
		for c := range row {
			add(c)
		}
	}
	return use, skipped
}

// insertSystemRow 把一行 JSON 值按目标列类型转换后 MA 插入（参数化，列名来自白名单 schema）。
func insertSystemRow(tx *gorm.DB, driver string, sch *schema.Schema, table string, cols []string, row map[string]json.RawMessage) error {
	colList := make([]string, len(cols))
	placeholders := make([]string, len(cols))
	vals := make([]any, len(cols))
	for i, c := range cols {
		colList[i] = quoteSystemIdentifier(c)
		placeholders[i] = "?"
		raw, ok := row[c]
		if !ok {
			vals[i] = nil
			continue
		}
		f := sch.FieldsByDBName[c]
		v, err := convertSystemValue(raw, f)
		if err != nil {
			return newBiz(errcode.CodeParamError, "列 %s.%s 的值类型不匹配：%v", table, c, err)
		}
		vals[i] = v
	}
	sqlStr := fmt.Sprintf("INSERT INTO %s (%s)", quoteSystemIdentifier(table), strings.Join(colList, ", "))
	if driver == "postgres" && containsString(cols, "id") {
		// PostgreSQL 对 GENERATED ALWAYS AS IDENTITY 的列需要显式声明覆盖系统生成值；
		// 该子句必须位于列清单之后、VALUES 之前。
		sqlStr += " OVERRIDING SYSTEM VALUE"
	}
	sqlStr += fmt.Sprintf(" VALUES (%s)", strings.Join(placeholders, ", "))
	if err := tx.Exec(sqlStr, vals...).Error; err != nil {
		return wrapBiz(errcode.CodeFailed, err, "插入表 %s 失败", table)
	}
	return nil
}

// convertSystemValue 按目标字段类型把 JSON 原始值转换为 Go 值（交给数据库驱动）。
func convertSystemValue(raw json.RawMessage, f *schema.Field) (any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	ft := f.FieldType
	kind := ""
	if ft.Kind().String() == "ptr" {
		ft = ft.Elem()
	}
	if ft.Kind().String() == "slice" && ft.Elem().Kind().String() == "uint8" {
		kind = "bytes"
	} else {
		switch ft.Kind().String() {
		case "bool":
			kind = "bool"
		case "int", "int8", "int16", "int32", "int64":
			// 目标列若是 bool 但 JSON 存储为 0/1，仍按 bool 处理。
			if f.DataType == "boolean" {
				kind = "bool"
			} else {
				kind = "int"
			}
		case "uint", "uint8", "uint16", "uint32", "uint64":
			kind = "uint"
		case "float32", "float64":
			kind = "float"
		case "string":
			kind = "string"
		case "struct":
			if ft.PkgPath() == "time" {
				kind = "time"
			} else {
				kind = "other"
			}
		default:
			kind = "other"
		}
	}
	switch kind {
	case "bool":
		var b bool
		if err := json.Unmarshal(raw, &b); err == nil {
			return b, nil
		}
		var n int64
		if err := json.Unmarshal(raw, &n); err == nil {
			return n != 0, nil
		}
		return nil, fmt.Errorf("期望布尔值，得到 %s", trimmed)
	case "int":
		return decodeJSONNumber(raw)
	case "uint":
		return decodeJSONNumber(raw)
	case "float":
		var fv float64
		if err := json.Unmarshal(raw, &fv); err != nil {
			return nil, err
		}
		return fv, nil
	case "time":
		var sv string
		if err := json.Unmarshal(raw, &sv); err != nil {
			return nil, err
		}
		if sv == "" {
			return nil, nil
		}
		if t, ok := parseSystemTime(sv); ok {
			return t, nil
		}
		return nil, fmt.Errorf("无法解析时间 %q", sv)
	case "bytes":
		var sv string
		if err := json.Unmarshal(raw, &sv); err != nil {
			return nil, err
		}
		return []byte(sv), nil
	case "string":
		// 列可以是字符串，也可能是被 JSON 序列化的数字/布尔：统一转成字符串。
		var sv string
		if err := json.Unmarshal(raw, &sv); err == nil {
			return sv, nil
		}
		return strings.Trim(trimmed, `"`), nil
	default:
		// 未知/其它字段类型：保持原文（字符串或嵌套 JSON），尽力交给驱动处理。
		var sv string
		if err := json.Unmarshal(raw, &sv); err == nil {
			return sv, nil
		}
		return trimmed, nil
	}
}

// decodeJSONNumber 解析 JSON 数字（容忍被写成字符串的数字与浮点表示）。
func decodeJSONNumber(raw json.RawMessage) (any, error) {
	trimmed := strings.TrimSpace(string(raw))
	trimmed = strings.Trim(trimmed, `"`)
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if strings.ContainsAny(trimmed, ".eE") {
		var fv float64
		if err := json.Unmarshal([]byte(trimmed), &fv); err != nil {
			return nil, err
		}
		return int64(fv), nil
	}
	var n int64
	if err := json.Unmarshal([]byte(trimmed), &n); err != nil {
		return nil, err
	}
	return n, nil
}

// fixAutoIncrementSequences 导入显式主键后修正自增序列，避免后续 INSERT 主键冲突。
func fixAutoIncrementSequences(tx *gorm.DB, driver string, tables []string) error {
	for _, t := range tables {
		// 表没有 id 列（如 sync_op）时跳过。
		var maxID int64
		if err := tx.Raw("SELECT COALESCE(MAX(id), 0) FROM " + quoteSystemIdentifier(t)).Scan(&maxID).Error; err != nil {
			continue
		}
		switch driver {
		case "sqlite":
			// sqlite_sequence 只在 AUTOINCREMENT 表插入过行后才有对应行；未命中时无影响。
			if err := tx.Exec("UPDATE sqlite_sequence SET seq = ? WHERE name = ? AND seq < ?", maxID, t, maxID).Error; err != nil {
				return wrapBiz(errcode.CodeFailed, err, "修正自增序列失败（%s）", t)
			}
		case "postgres":
			if maxID == 0 {
				if err := tx.Exec("SELECT setval(pg_get_serial_sequence(?, 'id'), 1, false)", t).Error; err != nil {
					return wrapBiz(errcode.CodeFailed, err, "修正自增序列失败（%s）", t)
				}
				continue
			}
			if err := tx.Exec("SELECT setval(pg_get_serial_sequence(?, 'id'), ?, true)", t, maxID).Error; err != nil {
				return wrapBiz(errcode.CodeFailed, err, "修正自增序列失败（%s）", t)
			}
		}
	}
	return nil
}

// quoteSystemIdentifier 用双引号包裹标识符（SQLite 与 PostgreSQL 都接受）。
// 表名/列名全部来自白名单 schema 或导出的列清单，不接受用户任意输入拼接。
func quoteSystemIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
