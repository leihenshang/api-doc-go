package job

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// RestoreSQLite replaces the live SQLite database with a plaintext backup file made by
// backupOnce (or any consistent snapshot). See RestoreSQLiteWithKey for encrypted backups.
func RestoreSQLite(dbPath, backupPath string) (saved string, err error) {
	return RestoreSQLiteForce(dbPath, backupPath, false)
}

// RestoreSQLiteForce is RestoreSQLite with an explicit override for the
// server-running marker. Normal restores refuse while the server marker file
// behaves as running; force is for a consciously stopped process or a stale
// marker.
func RestoreSQLiteForce(dbPath, backupPath string, force bool) (saved string, err error) {
	return RestoreSQLiteWithKey(dbPath, backupPath, "", force)
}

// RestoreSQLiteWithKey replaces the live SQLite database with a backup file.
// The caller must stop the server first: SQLite does not coordinate a file swap
// with other open connections.
//
// Safety rules:
//   - an encrypted backup (magic header) requires the correct encryptKey; it is
//     decrypted to a 0600 temp file first and a missing/wrong key refuses the
//     restore without touching the live database;
//   - the backup is copied to a temp file in the database directory and opened
//     there; PRAGMA quick_check must pass before anything is replaced;
//   - the current database is snapshotted to <db>.before-restore-<timestamp>
//     first, so a restore of the wrong backup can itself be rolled back;
//   - the restored file replaces the live file by rename and stale -wal/-shm/
//     -journal sidecars are removed, because they belong to the old database.
func RestoreSQLiteWithKey(dbPath, backupPath, encryptKey string, force bool) (saved string, err error) {
	absDB, absBackup, err := resolveRestorePaths(dbPath, backupPath)
	if err != nil {
		return "", err
	}
	if err := ensureNotRunning(absDB, force); err != nil {
		return "", err
	}
	if err := ensureBackupFile(absBackup); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(absDB), 0o755); err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	src, err := backupPlainSource(absBackup, encryptKey, filepath.Dir(absDB))
	if err != nil {
		return "", err
	}
	if src != absBackup {
		defer os.Remove(src)
	}
	tmp := absDB + ".restore.tmp"
	_ = os.Remove(tmp)
	if err := copyFileMode(src, tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("restore: 复制备份: %w", err)
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmp)
		}
	}()
	if err := checkSQLiteIntegrity(tmp); err != nil {
		return "", err
	}
	saved, err = snapshotCurrentSQLite(absDB)
	if err != nil {
		return "", err
	}
	if err := swapSQLiteDatabase(absDB, tmp); err != nil {
		return saved, err
	}
	cleanupTmp = false
	if err := os.Chmod(absDB, 0o600); err != nil {
		return saved, fmt.Errorf("restore: 设置权限: %w", err)
	}
	return saved, nil
}

// resolveRestorePaths 校验路径非空并转成绝对路径，拒绝数据库与备份为同一文件。
func resolveRestorePaths(dbPath, backupPath string) (absDB, absBackup string, err error) {
	if dbPath == "" {
		return "", "", fmt.Errorf("restore: 数据库路径为空")
	}
	if backupPath == "" {
		return "", "", fmt.Errorf("restore: 备份文件路径为空")
	}
	absDB, err = filepath.Abs(dbPath)
	if err != nil {
		return "", "", fmt.Errorf("restore: %w", err)
	}
	absBackup, err = filepath.Abs(backupPath)
	if err != nil {
		return "", "", fmt.Errorf("restore: %w", err)
	}
	if absDB == absBackup {
		return "", "", fmt.Errorf("restore: 数据库与备份是同一个文件")
	}
	return absDB, absBackup, nil
}

// ensureNotRunning 在非 force 模式下拒绝覆盖仍有 <db>.running 标记的数据库。
func ensureNotRunning(absDB string, force bool) error {
	if force {
		return nil
	}
	if _, err := os.Stat(absDB + ".running"); err == nil {
		return fmt.Errorf("restore: 检测到服务端正在运行（%s.running），请先停止服务；确认标记已过期可用 -force", absDB)
	}
	return nil
}

// ensureBackupFile 校验备份文件存在、不是目录且非空。
func ensureBackupFile(absBackup string) error {
	info, err := os.Stat(absBackup)
	if err != nil {
		return fmt.Errorf("restore: 读取备份: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		return fmt.Errorf("restore: 备份文件为空或不是文件")
	}
	return nil
}

// backupPlainSource 返回可直接读取的明文备份路径：加密备份先要求密钥并解密到
// tmpDir 下的 0600 临时文件（调用方负责删除），明文备份原样返回。
func backupPlainSource(absBackup, encryptKey, tmpDir string) (string, error) {
	encrypted, err := isEncryptedBackup(absBackup)
	if err != nil {
		return "", fmt.Errorf("restore: 读取备份: %w", err)
	}
	if !encrypted {
		if strings.TrimSpace(encryptKey) != "" {
			log.Printf("restore: 备份未加密，忽略所提供的密钥")
		}
		return absBackup, nil
	}
	if strings.TrimSpace(encryptKey) == "" {
		return "", fmt.Errorf("restore: 备份已加密，请通过 BACKUP_ENCRYPT_KEY 或 -key-file 提供密钥")
	}
	return decryptBackupToTemp(absBackup, encryptKey, tmpDir)
}

// snapshotCurrentSQLite 在替换前保存当前数据库；库还不存在时返回空字符串。
func snapshotCurrentSQLite(absDB string) (string, error) {
	if _, err := os.Stat(absDB); err != nil {
		return "", nil
	}
	// Keep the database we are about to replace. VACUUM INTO gives a
	// consistent snapshot including committed WAL pages; if the current file is
	// damaged beyond opening, fall back to copying the main file bytes.
	saved := absDB + ".before-restore-" + time.Now().Format("20060102-150405")
	if serr := snapshotSQLite(absDB, saved); serr != nil {
		_ = os.Remove(saved)
		if cerr := copyFileMode(absDB, saved, 0o600); cerr != nil {
			return "", fmt.Errorf("restore: 备份当前数据库失败: %v / %v", serr, cerr)
		}
	}
	return saved, nil
}

// swapSQLiteDatabase 清理旧旁路文件后把 tmp 原子改名为数据库文件。
func swapSQLiteDatabase(absDB, tmp string) error {
	// Remove sidecars before the swap: they describe the old database and
	// would corrupt the restored one if left behind.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if rerr := os.Remove(absDB + suffix); rerr != nil && !os.IsNotExist(rerr) {
			return fmt.Errorf("restore: 清理 %s: %w", suffix, rerr)
		}
	}
	if err := os.Rename(tmp, absDB); err != nil {
		return fmt.Errorf("restore: 替换数据库: %w", err)
	}
	return nil
}

// checkSQLiteIntegrity opens path read-write (read-only URL handling differs
// across drivers) and runs PRAGMA quick_check. The file is a temp copy, so
// opening it cannot touch the live database.
func checkSQLiteIntegrity(path string) error {
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return fmt.Errorf("restore: 无法打开备份: %w", err)
	}
	defer closeDB(db)
	var res string
	if err := db.Raw("PRAGMA quick_check").Scan(&res).Error; err != nil {
		return fmt.Errorf("restore: 校验备份失败: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("restore: 备份文件已损坏（quick_check: %s）", res)
	}
	return nil
}

// snapshotSQLite writes a consistent copy of src to dst via VACUUM INTO.
func snapshotSQLite(src, dst string) error {
	_ = os.Remove(dst)
	db, err := gorm.Open(sqlite.Open(src), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	defer closeDB(db)
	if err := db.Exec("VACUUM INTO ?", dst).Error; err != nil {
		_ = os.Remove(dst)
		return err
	}
	return os.Chmod(dst, 0o600)
}

func closeDB(db *gorm.DB) {
	if db == nil {
		return
	}
	if sqlDB, err := db.DB(); err == nil && sqlDB != nil {
		_ = sqlDB.Close()
	}
}

// SQLiteDBPath extracts the file path from a SQLite DSN (plain path or
// file:... URI), used for the server-running marker.
func SQLiteDBPath(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if strings.HasPrefix(dsn, "file:") {
		dsn = strings.TrimPrefix(dsn, "file:")
		if i := strings.IndexByte(dsn, '?'); i >= 0 {
			dsn = dsn[:i]
		}
	}
	return dsn
}

// ServerRunMarkerPath returns <db>.running for a SQLite DSN.
func ServerRunMarkerPath(dsn string) string {
	p := SQLiteDBPath(dsn)
	if p == "" || p == ":memory:" {
		return ""
	}
	return p + ".running"
}

// WriteServerRunMarker records that the server owns the database; restore
// refuses to overwrite while the marker exists.
func WriteServerRunMarker(path string) error {
	if path == "" {
		return nil
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(fmt.Sprintf("%d %s\n", os.Getpid(), time.Now().Format(time.RFC3339))), 0o600)
}

func copyFileMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}
