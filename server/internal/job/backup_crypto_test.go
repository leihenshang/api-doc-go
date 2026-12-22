package job

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"apidoc/internal/config"
)

// writeTestFile 写测试文件并收口权限。
func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestBackupCryptoRoundTrip 校验加密/解密往返（跨多个 64KiB 分块）以及错误密钥、
// 篡改、截断、明文探测的拒绝行为。
func TestBackupCryptoRoundTrip(t *testing.T) {
	dir := t.TempDir()
	plain := bytes.Repeat([]byte("apidoc-backup-payload-"), 12000) // > 2 个分块
	src := filepath.Join(dir, "plain.db")
	writeTestFile(t, src, plain)

	enc := filepath.Join(dir, "plain.db.enc")
	const key = "unit-test-high-entropy-key"
	if err := encryptBackupFile(src, enc, key); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	raw, err := os.ReadFile(enc)
	if err != nil {
		t.Fatalf("read encrypted: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte(backupMagic)) {
		t.Fatalf("encrypted file missing magic header")
	}
	if bytes.Contains(raw, []byte("apidoc-backup-payload-")) {
		t.Fatal("encrypted file leaks plaintext bytes")
	}
	if st, err := os.Stat(enc); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("encrypted file mode = %v (err=%v), want 0600", st.Mode().Perm(), err)
	}
	if ok, err := isEncryptedBackup(enc); err != nil || !ok {
		t.Fatalf("isEncryptedBackup(enc) = %v,%v want true", ok, err)
	}
	if ok, err := isEncryptedBackup(src); err != nil || ok {
		t.Fatalf("isEncryptedBackup(plain) = %v,%v want false", ok, err)
	}

	out := filepath.Join(dir, "out.db")
	if err := decryptBackupFile(enc, out, key); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decrypted content mismatch: got %d bytes want %d", len(got), len(plain))
	}

	wrong := filepath.Join(dir, "wrong.db")
	if err := decryptBackupFile(enc, wrong, "another-key"); !errors.Is(err, ErrBackupWrongKey) {
		t.Fatalf("wrong key err = %v, want ErrBackupWrongKey", err)
	}
	if _, err := os.Stat(wrong); !os.IsNotExist(err) {
		t.Fatalf("wrong-key decrypt left output file: %v", err)
	}

	tampered := append([]byte(nil), raw...)
	tampered[len(tampered)-5] ^= 0xff
	tamperedPath := filepath.Join(dir, "tampered.enc")
	writeTestFile(t, tamperedPath, tampered)
	if err := decryptBackupFile(tamperedPath, filepath.Join(dir, "t.db"), key); !errors.Is(err, ErrBackupWrongKey) {
		t.Fatalf("tampered err = %v, want ErrBackupWrongKey", err)
	}

	truncPath := filepath.Join(dir, "trunc.enc")
	writeTestFile(t, truncPath, raw[:len(raw)-10])
	if err := decryptBackupFile(truncPath, filepath.Join(dir, "tr.db"), key); err == nil {
		t.Fatal("truncated ciphertext must be rejected")
	}

	emptySrc := filepath.Join(dir, "empty.bin")
	writeTestFile(t, emptySrc, nil)
	emptyEnc := filepath.Join(dir, "empty.enc")
	if err := encryptBackupFile(emptySrc, emptyEnc, key); err != nil {
		t.Fatalf("encrypt empty: %v", err)
	}
	emptyOut := filepath.Join(dir, "empty.out")
	if err := decryptBackupFile(emptyEnc, emptyOut, key); err != nil {
		t.Fatalf("decrypt empty: %v", err)
	}
	if b, _ := os.ReadFile(emptyOut); len(b) != 0 {
		t.Fatalf("decrypt empty = %d bytes, want 0", len(b))
	}
}

// TestBackupSQLiteEncryptedAndRestore 校验 SQLite 加密备份：落盘即密文、无明文残留，
// 恢复时缺失/错误密钥拒绝且不改动当前库，正确密钥可完整恢复。
func TestBackupSQLiteEncryptedAndRestore(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "apidoc.db")
	cfg := &config.Config{}
	cfg.DB.Driver = "sqlite"
	cfg.DB.DSN = dbPath
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	cfg.Backup.EncryptKey = "restore-round-trip-key"

	db := openTestDB(t, dbPath)
	if err := db.Exec("CREATE TABLE t (v TEXT)").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Exec("INSERT INTO t VALUES ('secret-payload')").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := backupOnce(db, cfg); err != nil {
		t.Fatalf("backupOnce: %v", err)
	}
	names, err := backupNames(cfg.Backup.Dir)
	if err != nil || len(names) != 1 {
		t.Fatalf("backups = %v (err=%v)", names, err)
	}
	backupPath := filepath.Join(cfg.Backup.Dir, names[0])
	if !strings.HasSuffix(names[0], "-apidoc.db.enc") {
		t.Fatalf("encrypted backup name = %q, want .db.enc suffix", names[0])
	}
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte(backupMagic)) {
		t.Fatal("encrypted backup missing magic header")
	}
	if bytes.Contains(raw, []byte("SQLite format 3")) || bytes.Contains(raw, []byte("secret-payload")) {
		t.Fatal("encrypted backup leaks plaintext database content")
	}
	entries, _ := os.ReadDir(cfg.Backup.Dir)
	if len(entries) != 1 {
		t.Fatalf("backup dir should only contain the encrypted file, got %d entries", len(entries))
	}
	if err := db.Exec("UPDATE t SET v = 'mutated'").Error; err != nil {
		t.Fatalf("update: %v", err)
	}
	closeDB(db)

	// 缺少密钥：拒绝且当前库保持 mutated。
	if _, err := RestoreSQLiteWithKey(dbPath, backupPath, "", false); err == nil {
		t.Fatal("encrypted backup without key must be rejected")
	}
	assertSQLiteValue(t, dbPath, "mutated")
	// 错误密钥：拒绝且当前库保持 mutated，无临时文件残留。
	if _, err := RestoreSQLiteWithKey(dbPath, backupPath, "wrong-key", false); err == nil {
		t.Fatal("encrypted backup with wrong key must be rejected")
	}
	assertSQLiteValue(t, dbPath, "mutated")
	// 正确密钥：恢复成功。
	if _, err := RestoreSQLiteWithKey(dbPath, backupPath, cfg.Backup.EncryptKey, false); err != nil {
		t.Fatalf("restore with key: %v", err)
	}
	assertSQLiteValue(t, dbPath, "secret-payload")
	// 恢复结束后不得残留解密/替换临时文件。
	entries, _ = os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".dec") || strings.HasSuffix(e.Name(), ".restore.tmp") {
			t.Fatalf("restore left temporary file %q", e.Name())
		}
	}
}

// TestPruneBackupsRecognizesNewSuffixes 校验轮转识别 SQLite/PostgreSQL 与 .enc 备份，
// 忽略 .tmp 半成品，并保持默认保留 7 份。
func TestPruneBackupsRecognizesNewSuffixes(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{
		"20260101-000000.000000000-apidoc.db",
		"20260102-000000.000000000-apidoc.db.enc",
		"20260103-000000.000000000-apidoc.dump",
		"20260104-000000.000000000-apidoc.dump.enc",
		"20260105-000000.000000000-apidoc.db.tmp",
	} {
		writeTestFile(t, filepath.Join(dir, name), []byte("x"))
	}
	cfg := &config.Config{}
	cfg.Backup.Dir = dir
	cfg.Backup.Retention = 2
	if err := pruneBackups(cfg); err != nil {
		t.Fatalf("prune: %v", err)
	}
	remaining := map[string]bool{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		remaining[e.Name()] = true
	}
	if !remaining["20260104-000000.000000000-apidoc.dump.enc"] || !remaining["20260103-000000.000000000-apidoc.dump"] {
		t.Fatalf("newest two backups should remain: %v", remaining)
	}
	if remaining["20260101-000000.000000000-apidoc.db"] || remaining["20260102-000000.000000000-apidoc.db.enc"] {
		t.Fatalf("old backups should be pruned: %v", remaining)
	}
	if !remaining["20260105-000000.000000000-apidoc.db.tmp"] {
		t.Fatalf(".tmp entry must not be treated as a backup or deleted: %v", remaining)
	}

	// 默认保留 7 份。
	dir2 := t.TempDir()
	for i := 0; i < 9; i++ {
		name := "2026010" + string(rune('1'+i)) + "-000000.000000000-apidoc.dump.enc"
		writeTestFile(t, filepath.Join(dir2, name), []byte("x"))
	}
	cfg2 := &config.Config{}
	cfg2.Backup.Dir = dir2
	if err := pruneBackups(cfg2); err != nil {
		t.Fatalf("prune default: %v", err)
	}
	names, err := backupNames(dir2)
	if err != nil || len(names) != defaultBackupRetention {
		t.Fatalf("default retention kept %d (err=%v), want %d", len(names), err, defaultBackupRetention)
	}
}

// assertSQLiteValue 断言数据库单表 t(v) 的值为 want。
func assertSQLiteValue(t *testing.T, dbPath, want string) {
	t.Helper()
	db := openTestDB(t, dbPath)
	defer closeDB(db)
	var got string
	if err := db.Raw("SELECT v FROM t").Scan(&got).Error; err != nil {
		t.Fatalf("query %s: %v", dbPath, err)
	}
	if got != want {
		t.Fatalf("value = %q, want %q", got, want)
	}
}
