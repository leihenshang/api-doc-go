package job

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"apidoc/internal/config"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openRestoreTestDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	return db
}

func TestRestoreSQLiteReplacesAndKeepsCurrentSnapshot(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "apidoc.db")
	backupPath := filepath.Join(dir, "backup-apidoc.db")

	db := openRestoreTestDB(t, dbPath)
	if err := db.Exec(`CREATE TABLE t (id integer primary key, name text)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO t (id, name) VALUES (1, 'before')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`VACUUM INTO ?`, backupPath).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE t SET name = 'after' WHERE id = 1`).Error; err != nil {
		t.Fatal(err)
	}
	closeDB(db)
	// A stale sidecar must not survive the restore.
	if err := os.WriteFile(dbPath+"-wal", []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}

	saved, err := RestoreSQLite(dbPath, backupPath)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if saved == "" {
		t.Fatal("previous database was not saved")
	}
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Errorf("stale wal sidecar should be removed: %v", err)
	}

	restored := openRestoreTestDB(t, dbPath)
	defer closeDB(restored)
	var name string
	if err := restored.Raw(`SELECT name FROM t WHERE id = 1`).Scan(&name).Error; err != nil {
		t.Fatalf("query restored db: %v", err)
	}
	if name != "before" {
		t.Errorf("restored name = %q, want before", name)
	}

	prev := openRestoreTestDB(t, saved)
	defer closeDB(prev)
	var prevName string
	if err := prev.Raw(`SELECT name FROM t WHERE id = 1`).Scan(&prevName).Error; err != nil {
		t.Fatalf("query saved db: %v", err)
	}
	if prevName != "after" {
		t.Errorf("saved current database name = %q, want after", prevName)
	}
}

func TestRestoreSQLiteRejectsBrokenBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "apidoc.db")
	db := openRestoreTestDB(t, dbPath)
	if err := db.Exec(`CREATE TABLE t (id integer primary key)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO t (id) VALUES (7)`).Error; err != nil {
		t.Fatal(err)
	}
	closeDB(db)

	bad := filepath.Join(dir, "broken-apidoc.db")
	if err := os.WriteFile(bad, []byte("this is not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSQLite(dbPath, bad); err == nil {
		t.Fatal("a broken backup must be rejected")
	}
	// The live database must be intact: the old row is still there.
	still := openRestoreTestDB(t, dbPath)
	defer closeDB(still)
	var n int64
	if err := still.Raw(`SELECT count(*) FROM t`).Scan(&n).Error; err != nil || n != 1 {
		t.Errorf("live db changed after failed restore: count=%d err=%v", n, err)
	}
}

// End-to-end: a backup made by the scheduled backup job restores cleanly.
func TestRestoreBackupMadeByJob(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "apidoc.db")
	db := openRestoreTestDB(t, dbPath)
	if err := db.Exec(`CREATE TABLE t (id integer primary key, v text)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO t (id, v) VALUES (1, 'old')`).Error; err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	if err := backupOnce(db, cfg); err != nil {
		t.Fatalf("backupOnce: %v", err)
	}
	names, err := backupNames(cfg.Backup.Dir)
	if err != nil || len(names) != 1 {
		t.Fatalf("backups = %v (err=%v)", names, err)
	}
	if err := db.Exec(`UPDATE t SET v = 'new' WHERE id = 1`).Error; err != nil {
		t.Fatal(err)
	}
	closeDB(db)

	if _, err := RestoreSQLite(dbPath, filepath.Join(cfg.Backup.Dir, names[0])); err != nil {
		t.Fatalf("restore job backup: %v", err)
	}
	restored := openRestoreTestDB(t, dbPath)
	defer closeDB(restored)
	var v string
	if err := restored.Raw(`SELECT v FROM t WHERE id = 1`).Scan(&v).Error; err != nil || v != "old" {
		t.Errorf("restored v = %q err=%v, want old", v, err)
	}
}

// A running server's marker prevents an accidental restore over a live
// database; force overrides it for a stale marker after stopping the server.
func TestRestoreSQLiteRefusesRunningServerMarker(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "apidoc.db")
	backupPath := filepath.Join(dir, "backup-apidoc.db")
	db := openRestoreTestDB(t, dbPath)
	if err := db.Exec(`CREATE TABLE t (id integer primary key, v text)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO t (id, v) VALUES (1, 'current')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`VACUUM INTO ?`, backupPath).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE t SET v = 'changed' WHERE id = 1`).Error; err != nil {
		t.Fatal(err)
	}
	closeDB(db)

	marker := ServerRunMarkerPath(dbPath)
	if err := WriteServerRunMarker(marker); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreSQLite(dbPath, backupPath); err == nil {
		t.Fatal("restore should refuse while the server marker exists")
	}
	// Database must be untouched by the refused restore.
	check := openRestoreTestDB(t, dbPath)
	var v string
	if err := check.Raw(`SELECT v FROM t WHERE id = 1`).Scan(&v).Error; err != nil || v != "changed" {
		closeDB(check)
		t.Fatalf("refused restore changed db: v=%q err=%v", v, err)
	}
	closeDB(check)

	if _, err := RestoreSQLiteForce(dbPath, backupPath, true); err != nil {
		t.Fatalf("forced restore: %v", err)
	}
	restored := openRestoreTestDB(t, dbPath)
	defer closeDB(restored)
	if err := restored.Raw(`SELECT v FROM t WHERE id = 1`).Scan(&v).Error; err != nil || v != "current" {
		t.Fatalf("restored v = %q err=%v, want current", v, err)
	}
}

// Backups start with the process instead of waiting a whole interval, so a
// frequently restarted server still produces snapshots.
func TestStartBackupWritesAtStartup(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.DB.Driver = "sqlite"
	cfg.DB.DSN = filepath.Join(dir, "apidoc.db")
	cfg.Backup.Enabled = true
	cfg.Backup.IntervalMinutes = 60
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	cfg.Backup.Retention = 3
	db := openRestoreTestDB(t, cfg.DB.DSN)
	if err := db.Exec(`CREATE TABLE t (id integer primary key)`).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	wait := StartBackup(ctx, db, cfg)
	deadline := time.Now().Add(3 * time.Second)
	var names []string
	for time.Now().Before(deadline) {
		names, _ = backupNames(cfg.Backup.Dir)
		if len(names) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	wait()
	closeDB(db)
	if len(names) == 0 {
		t.Fatal("startup backup did not appear")
	}
}
