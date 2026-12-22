package job

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pgRestoreStubBody 模拟 pg_restore：记录每次调用的参数、连接环境变量、归档路径与内容。
const pgRestoreStubBody = `
last=""
for a in "$@"; do last="$a"; done
{
  printf 'call\nargs:'
  for a in "$@"; do printf '|%s' "$a"; done
  printf '\n'
  printf 'PGHOST=%s\nPGPORT=%s\nPGUSER=%s\nPGPASSWORD=%s\nPGDATABASE=%s\n' "$PGHOST" "$PGPORT" "$PGUSER" "$PGPASSWORD" "$PGDATABASE"
  printf 'archive=%s\n' "$last"
  printf 'content=%s\n' "$(cat "$last" 2>/dev/null)"
} >> "$LOG"
exit 0
`

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestRestorePostgresPlainArchive 校验恢复流程：先 --list 校验归档，再 --no-owner 导入；
// 口令只经环境变量，不出现在命令行参数中。
func TestRestorePostgresPlainArchive(t *testing.T) {
	dir := t.TempDir()
	stub, logPath := writeStubScript(t, dir, "pg_restore", pgRestoreStubBody, "pg_restore.log")
	backupPath := filepath.Join(dir, "20260101-000000.000000000-apidoc.dump")
	mustWriteFile(t, backupPath, "FAKE-PG-ARCHIVE")

	dsn := "host=db.local port=5433 user=apidoc password=s3cr3t dbname=apidocdb sslmode=disable"
	err := RestorePostgres(PostgresRestoreOptions{DSN: dsn, BackupPath: backupPath, PgRestorePath: stub})
	if err != nil {
		t.Fatalf("RestorePostgres: %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read stub log: %v", err)
	}
	logText := string(raw)
	if got := strings.Count(logText, "call\nargs:"); got != 2 {
		t.Fatalf("pg_restore invocations = %d, want 2 (validate + restore):\n%s", got, logText)
	}
	argsLines := collectPrefixed(logText, "args:")
	if len(argsLines) != 2 {
		t.Fatalf("args lines = %v, want 2", argsLines)
	}
	if !strings.Contains(argsLines[0], "|--list") || !strings.Contains(argsLines[0], "|"+backupPath) {
		t.Fatalf("first call should validate archive: %s", argsLines[0])
	}
	for _, want := range []string{"|--no-owner", "|--no-privileges", "|--exit-on-error", "|" + backupPath} {
		if !strings.Contains(argsLines[1], want) {
			t.Fatalf("restore call missing %q: %s", want, argsLines[1])
		}
	}
	for i, line := range argsLines {
		if strings.Contains(line, "s3cr3t") || strings.Contains(line, "--dbname") {
			t.Fatalf("call %d leaks password or passes --dbname: %s", i, line)
		}
	}
	for _, want := range []string{
		"PGHOST=db.local", "PGPORT=5433", "PGUSER=apidoc", "PGPASSWORD=s3cr3t", "PGDATABASE=apidocdb",
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("stub log missing env %q:\n%s", want, logText)
		}
	}
	if !strings.Contains(logText, "content=FAKE-PG-ARCHIVE") {
		t.Fatalf("archive content not passed to pg_restore:\n%s", logText)
	}
}

// TestRestorePostgresEncryptedArchive 校验加密归档：正确密钥解密到临时文件并被清理，
// 缺失/错误密钥直接拒绝且不调用 pg_restore。
func TestRestorePostgresEncryptedArchive(t *testing.T) {
	dir := t.TempDir()
	stub, logPath := writeStubScript(t, dir, "pg_restore", pgRestoreStubBody, "pg_restore.log")
	plain := filepath.Join(dir, "plain.dump")
	mustWriteFile(t, plain, "FAKE-ENCRYPTED-ARCHIVE-BODY")
	enc := filepath.Join(dir, "20260101-000000.000000000-apidoc.dump.enc")
	const key = "unit-test-restore-key"
	if err := encryptBackupFile(plain, enc, key); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	opts := PostgresRestoreOptions{
		DSN: "host=localhost dbname=apidoc password=pw", BackupPath: enc, PgRestorePath: stub,
	}

	if err := RestorePostgres(opts); err == nil {
		t.Fatal("encrypted archive without key must be rejected")
	}
	opts.EncryptKey = "wrong-key"
	if err := RestorePostgres(opts); err == nil {
		t.Fatal("encrypted archive with wrong key must be rejected")
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("pg_restore must not be invoked for missing/wrong key: %v", err)
	}

	opts.EncryptKey = key
	if err := RestorePostgres(opts); err != nil {
		t.Fatalf("RestorePostgres encrypted: %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read stub log: %v", err)
	}
	logText := string(raw)
	if !strings.Contains(logText, "content=FAKE-ENCRYPTED-ARCHIVE-BODY") {
		t.Fatalf("pg_restore did not receive decrypted content:\n%s", logText)
	}
	archives := collectPrefixed(logText, "archive=")
	if len(archives) == 0 {
		t.Fatalf("no archive path recorded:\n%s", logText)
	}
	for _, a := range archives {
		if a == enc {
			t.Fatalf("pg_restore was handed the encrypted file directly")
		}
		if _, err := os.Stat(a); !os.IsNotExist(err) {
			t.Fatalf("decrypted temp file %s was not cleaned up: %v", a, err)
		}
	}
	// 原始密文文件保持不变。
	encRaw, _ := os.ReadFile(enc)
	if !strings.HasPrefix(string(encRaw), backupMagic) {
		t.Fatal("original encrypted backup was modified")
	}
}

// TestRestorePostgresValidationFailureRedactsPassword 校验 --list 失败时报错且不导入，
// 并且 stderr 中的口令被替换为 ***。
func TestRestorePostgresValidationFailureRedactsPassword(t *testing.T) {
	dir := t.TempDir()
	stub, _ := writeStubScript(t, dir, "pg_restore_fail", `echo "invalid archive for s3cr3t" >&2; exit 1`, "unused.log")
	backupPath := filepath.Join(dir, "broken.dump")
	mustWriteFile(t, backupPath, "NOT-A-PG-ARCHIVE")
	err := RestorePostgres(PostgresRestoreOptions{
		DSN:           "host=localhost dbname=apidoc password=s3cr3t",
		BackupPath:    backupPath,
		PgRestorePath: stub,
	})
	if err == nil {
		t.Fatal("invalid archive must fail validation")
	}
	if !strings.Contains(err.Error(), "备份校验失败") {
		t.Fatalf("error = %v, want validation failure", err)
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("error leaked password: %v", err)
	}
	if !strings.Contains(err.Error(), "***") {
		t.Fatalf("error should show redacted marker: %v", err)
	}
}

// TestRestorePostgresMissingTool 校验缺少 pg_restore 时给出明确错误。
func TestRestorePostgresMissingTool(t *testing.T) {
	dir := t.TempDir()
	backupPath := filepath.Join(dir, "backup.dump")
	mustWriteFile(t, backupPath, "X")
	err := RestorePostgres(PostgresRestoreOptions{
		DSN:           "host=localhost dbname=apidoc",
		BackupPath:    backupPath,
		PgRestorePath: filepath.Join(dir, "no-such-pg_restore"),
	})
	if err == nil || !strings.Contains(err.Error(), "pg_restore") {
		t.Fatalf("error = %v, want missing pg_restore", err)
	}
	if err := RestorePostgres(PostgresRestoreOptions{DSN: "host=localhost", BackupPath: ""}); err == nil {
		t.Fatal("empty backup path must be rejected")
	}
	if err := RestorePostgres(PostgresRestoreOptions{DSN: "", BackupPath: backupPath}); err == nil {
		t.Fatal("empty DSN must be rejected")
	}
}

// collectPrefixed 取出日志中所有以 prefix 开头的行（去掉前缀）。
func collectPrefixed(text, prefix string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			out = append(out, strings.TrimPrefix(line, prefix))
		}
	}
	return out
}
