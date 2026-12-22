package job

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PostgresRestoreOptions 是 PostgreSQL 备份恢复的参数。
type PostgresRestoreOptions struct {
	// DSN 目标 PostgreSQL 连接串（建议指向空库）。
	DSN string
	// BackupPath 备份文件路径（pg_dump 自定义格式 .dump，可为 .enc 加密备份）。
	BackupPath string
	// EncryptKey 加密备份口令；加密备份缺失或错误会被拒绝。
	EncryptKey string
	// PgRestorePath 可选的 pg_restore 路径；为空时从 PATH 查找。
	PgRestorePath string
}

// RestorePostgres 校验并恢复一份 pg_dump 自定义格式备份到 DSN 指定的数据库。
//
// 安全约束：
//   - 命令用 exec.Command 参数逐个传递（无 shell 拼接），口令只经 PG* 环境变量；
//   - 加密备份先解密到 0600 临时文件，结束后删除；缺失/错误密钥直接拒绝；
//   - 恢复前用 `pg_restore --list` 校验归档完整性（同时验证解密结果可用）；
//   - pg_restore 无法整体回滚，目标库应为空库且必须先停止服务端。
func RestorePostgres(opts PostgresRestoreOptions) error {
	dsn := strings.TrimSpace(opts.DSN)
	if dsn == "" {
		return fmt.Errorf("restore: PostgreSQL DSN 为空（用 -dsn 或 DB_DSN 指定）")
	}
	if strings.TrimSpace(opts.BackupPath) == "" {
		return fmt.Errorf("restore: 备份文件路径为空")
	}
	absBackup, err := filepath.Abs(opts.BackupPath)
	if err != nil {
		return fmt.Errorf("restore: %w", err)
	}
	if err := ensureBackupFile(absBackup); err != nil {
		return err
	}
	pgRestore, err := resolvePgRestore(opts.PgRestorePath)
	if err != nil {
		return err
	}
	archive, cleanup, err := preparePostgresArchive(absBackup, opts.EncryptKey)
	if err != nil {
		return err
	}
	defer cleanup()
	return restorePostgresArchive(pgRestore, dsn, archive)
}

// preparePostgresArchive 返回可供 pg_restore 读取的明文归档路径与清理函数。
func preparePostgresArchive(absBackup, encryptKey string) (archive string, cleanup func(), err error) {
	encrypted, err := isEncryptedBackup(absBackup)
	if err != nil {
		return "", nil, fmt.Errorf("restore: 读取备份: %w", err)
	}
	if !encrypted {
		if strings.TrimSpace(encryptKey) != "" {
			log.Printf("restore: 备份未加密，忽略所提供的密钥")
		}
		return absBackup, func() {}, nil
	}
	if strings.TrimSpace(encryptKey) == "" {
		return "", nil, fmt.Errorf("restore: 备份已加密，请通过 BACKUP_ENCRYPT_KEY 或 -key-file 提供密钥")
	}
	tmp, err := decryptBackupToTemp(absBackup, encryptKey, filepath.Dir(absBackup))
	if err != nil {
		return "", nil, err
	}
	return tmp, func() { _ = os.Remove(tmp) }, nil
}

// resolvePgRestore 返回可执行的 pg_restore 路径（显式配置优先，其次 PATH）。
func resolvePgRestore(configured string) (string, error) {
	p := strings.TrimSpace(configured)
	if p == "" {
		p = pgRestoreTool
	}
	if path, err := exec.LookPath(p); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("restore: 未找到 pg_restore（请安装 postgresql-client 或通过 -pg-restore 指定路径）")
}

// restorePostgresArchive 先 `pg_restore --list` 校验归档，再导入目标库（目标库需为空）。
func restorePostgresArchive(pgRestore, dsn, archive string) error {
	env, err := pgToolEnv(dsn)
	if err != nil {
		return fmt.Errorf("restore: 解析 PostgreSQL DSN: %w", err)
	}
	if stderr, err := runPgRestoreTool(pgRestore, env, "--list", archive); err != nil {
		return fmt.Errorf("restore: 备份校验失败（需要 pg_dump 自定义格式归档）: %v: %s",
			err, redactDSNSecrets(stderr, dsn))
	}
	stderr, err := runPgRestoreTool(pgRestore, env, "--no-owner", "--no-privileges", "--exit-on-error", archive)
	if err != nil {
		return fmt.Errorf("restore: pg_restore 执行失败: %v: %s", err, redactDSNSecrets(stderr, dsn))
	}
	return nil
}

// runPgRestoreTool 执行一次 pg_restore，返回 stderr 文本（截断）与错误。
// 不传 --dbname：连接参数全部走 PG* 环境变量，避免口令进入进程参数。
func runPgRestoreTool(pgRestore string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), pgCommandTimeout)
	defer cancel()
	var stderr limitedBuffer
	cmd := exec.CommandContext(ctx, pgRestore, args...)
	cmd.Env = env
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stderr.String(), err
}
