package job

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// RestoreSQLite replaces the live SQLite database with a backup file made by
// backupOnce (or any consistent snapshot). The caller must stop the server
// first: SQLite does not coordinate a file swap with other open connections.
//
// Safety rules:
//   - the backup is copied to a temp file in the database directory and opened
//     there; PRAGMA quick_check must pass before anything is replaced;
//   - the current database is snapshotted to <db>.before-restore-<timestamp>
//     first, so a restore of the wrong backup can itself be rolled back;
//   - the restored file replaces the live file by rename and stale -wal/-shm/
//     -journal sidecars are removed, because they belong to the old database.
func RestoreSQLite(dbPath, backupPath string) (saved string, err error) {
	if dbPath == "" {
		return "", fmt.Errorf("restore: 数据库路径为空")
	}
	if backupPath == "" {
		return "", fmt.Errorf("restore: 备份文件路径为空")
	}
	absDB, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	absBackup, err := filepath.Abs(backupPath)
	if err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	if absDB == absBackup {
		return "", fmt.Errorf("restore: 数据库与备份是同一个文件")
	}
	info, err := os.Stat(absBackup)
	if err != nil {
		return "", fmt.Errorf("restore: 读取备份: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		return "", fmt.Errorf("restore: 备份文件为空或不是文件")
	}
	if err := os.MkdirAll(filepath.Dir(absDB), 0o755); err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}

	tmp := absDB + ".restore.tmp"
	_ = os.Remove(tmp)
	if err := copyFileMode(absBackup, tmp, 0o600); err != nil {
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

	// Keep the database we are about to replace. VACUUM INTO gives a
	// consistent snapshot including committed WAL pages; if the current file is
	// damaged beyond opening, fall back to copying the main file bytes.
	if _, err := os.Stat(absDB); err == nil {
		saved = absDB + ".before-restore-" + time.Now().Format("20060102-150405")
		if serr := snapshotSQLite(absDB, saved); serr != nil {
			_ = os.Remove(saved)
			if cerr := copyFileMode(absDB, saved, 0o600); cerr != nil {
				return "", fmt.Errorf("restore: 备份当前数据库失败: %v / %v", serr, cerr)
			}
		}
	}

	// Remove sidecars before the swap: they describe the old database and
	// would corrupt the restored one if left behind.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if rerr := os.Remove(absDB + suffix); rerr != nil && !os.IsNotExist(rerr) {
			return saved, fmt.Errorf("restore: 清理 %s: %w", suffix, rerr)
		}
	}
	if err := os.Rename(tmp, absDB); err != nil {
		return saved, fmt.Errorf("restore: 替换数据库: %w", err)
	}
	cleanupTmp = false
	if err := os.Chmod(absDB, 0o600); err != nil {
		return saved, fmt.Errorf("restore: 设置权限: %w", err)
	}
	return saved, nil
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
