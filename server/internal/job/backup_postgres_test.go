package job

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"apidoc/internal/config"
)

// writeStubScript 在 dir 下写一个可执行 sh 脚本，返回脚本路径与脚本内嵌的日志路径。
func writeStubScript(t *testing.T, dir, name, body string, logName string) (script, logPath string) {
	t.Helper()
	logPath = filepath.Join(dir, logName)
	script = filepath.Join(dir, name)
	full := "#!/bin/sh\nLOG='" + logPath + "'\n" + body
	if err := os.WriteFile(script, []byte(full), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", name, err)
	}
	return script, logPath
}

// pgDumpStubBody 模拟 pg_dump：记录参数与连接环境变量，并把固定内容写到 --file= 路径。
const pgDumpStubBody = `
out=""
: > "$LOG"
{
  printf 'args:'
  for a in "$@"; do printf '|%s' "$a"; done
  printf '\n'
  printf 'PGHOST=%s\nPGPORT=%s\nPGUSER=%s\nPGPASSWORD=%s\nPGDATABASE=%s\nPGSSLMODE=%s\n' "$PGHOST" "$PGPORT" "$PGUSER" "$PGPASSWORD" "$PGDATABASE" "$PGSSLMODE"
} > "$LOG"
for a in "$@"; do
  case "$a" in
    --file=*) out="${a#--file=}" ;;
  esac
done
[ -n "$out" ] || exit 3
printf 'FAKE-PG-DUMP-CONTENT' > "$out"
`

// TestBackupPostgresUsesPgDumpStub 校验 PostgreSQL 内置备份通过 pg_dump 执行：
// 参数无 shell 拼接、口令不进 argv 而经 PG* 环境变量、输出为时间戳 .dump 且权限 0600。
func TestBackupPostgresUsesPgDumpStub(t *testing.T) {
	dir := t.TempDir()
	script, logPath := writeStubScript(t, dir, "pg_dump", pgDumpStubBody, "pg_dump.log")
	cfg := &config.Config{}
	cfg.DB.Driver = "postgres"
	cfg.DB.DSN = "host=db.internal port=5433 user=apidoc password='s3cr3t pw' dbname=apidocdb sslmode=require TimeZone=UTC"
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	cfg.Backup.PgDumpPath = script
	if err := backupOnce(nil, cfg); err != nil {
		t.Fatalf("backupOnce: %v", err)
	}
	names, err := backupNames(cfg.Backup.Dir)
	if err != nil || len(names) != 1 {
		t.Fatalf("backups = %v (err=%v)", names, err)
	}
	if !strings.HasSuffix(names[0], "-apidoc.dump") {
		t.Fatalf("postgres backup name = %q, want -apidoc.dump", names[0])
	}
	full := filepath.Join(cfg.Backup.Dir, names[0])
	st, err := os.Stat(full)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v (err=%v), want 0600", st.Mode().Perm(), err)
	}
	if body, _ := os.ReadFile(full); string(body) != "FAKE-PG-DUMP-CONTENT" {
		t.Fatalf("backup content = %q", body)
	}
	logRaw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read stub log: %v", err)
	}
	logText := string(logRaw)
	for _, want := range []string{
		"|--format=custom", "|--no-owner", "|--no-privileges", "|--file=",
		"PGHOST=db.internal", "PGPORT=5433", "PGUSER=apidoc", "PGPASSWORD=s3cr3t pw",
		"PGDATABASE=apidocdb", "PGSSLMODE=require",
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("pg_dump invocation missing %q:\n%s", want, logText)
		}
	}
	argsLine := strings.SplitN(logText, "\n", 2)[0]
	if strings.Contains(argsLine, "s3cr3t") {
		t.Fatalf("password must not appear in argv: %s", argsLine)
	}
}

// TestBackupPostgresEncrypted 校验 PostgreSQL 备份加密：落盘 .dump.enc、无明文残留，可解密还原。
func TestBackupPostgresEncrypted(t *testing.T) {
	dir := t.TempDir()
	script, _ := writeStubScript(t, dir, "pg_dump", pgDumpStubBody, "pg_dump.log")
	cfg := &config.Config{}
	cfg.DB.Driver = "postgres"
	cfg.DB.DSN = "postgres://apidoc:p%40ss@db.internal:5432/apidocdb?sslmode=require"
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	cfg.Backup.PgDumpPath = script
	cfg.Backup.EncryptKey = "pg-backup-key"
	if err := backupOnce(nil, cfg); err != nil {
		t.Fatalf("backupOnce: %v", err)
	}
	names, err := backupNames(cfg.Backup.Dir)
	if err != nil || len(names) != 1 {
		t.Fatalf("backups = %v (err=%v)", names, err)
	}
	if !strings.HasSuffix(names[0], "-apidoc.dump.enc") {
		t.Fatalf("encrypted postgres backup = %q, want .dump.enc", names[0])
	}
	raw, err := os.ReadFile(filepath.Join(cfg.Backup.Dir, names[0]))
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if !bytes.HasPrefix(raw, []byte(backupMagic)) || bytes.Contains(raw, []byte("FAKE-PG-DUMP-CONTENT")) {
		t.Fatalf("encrypted postgres backup is not ciphertext")
	}
	entries, _ := os.ReadDir(cfg.Backup.Dir)
	if len(entries) != 1 {
		t.Fatalf("plaintext temp file leaked: %d entries", len(entries))
	}
	dec := filepath.Join(dir, "decrypted.dump")
	if err := decryptBackupFile(filepath.Join(cfg.Backup.Dir, names[0]), dec, cfg.Backup.EncryptKey); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if body, _ := os.ReadFile(dec); string(body) != "FAKE-PG-DUMP-CONTENT" {
		t.Fatalf("decrypted content = %q", body)
	}
}

// TestBackupPostgresMissingPgDumpNotSilent 校验缺少 pg_dump 时不会每次崩溃或静默：
// 启动即告警并把状态标为「备份未启用」，循环仍能随 ctx 正常退出。
func TestBackupPostgresMissingPgDumpNotSilent(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.DB.Driver = "postgres"
	cfg.DB.DSN = "host=localhost dbname=apidoc"
	cfg.Backup.Enabled = true
	cfg.Backup.IntervalMinutes = 60
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	cfg.Backup.PgDumpPath = filepath.Join(dir, "definitely-not-pg_dump")

	ctx, cancel := context.WithCancel(context.Background())
	wait := StartBackup(ctx, nil, cfg)
	st := CurrentBackupStatus()
	if !st.Enabled || st.Available || !strings.Contains(st.Reason, "pg_dump") {
		t.Fatalf("status = %+v, want enabled+unavailable with pg_dump reason", st)
	}
	cancel()
	done := make(chan struct{})
	go func() { wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("backup loop did not stop after cancel")
	}
	if _, err := os.Stat(cfg.Backup.Dir); !os.IsNotExist(err) {
		t.Fatalf("no backup should be written when pg_dump is missing: %v", err)
	}
	if err := backupOnce(nil, cfg); err == nil {
		t.Fatal("backupOnce must return an error when pg_dump is missing")
	}
}

// TestStartBackupPostgresWritesAtStartup 校验配置了可用的 pg_dump 时启动即备份并更新状态。
func TestStartBackupPostgresWritesAtStartup(t *testing.T) {
	dir := t.TempDir()
	script, _ := writeStubScript(t, dir, "pg_dump", pgDumpStubBody, "pg_dump.log")
	cfg := &config.Config{}
	cfg.DB.Driver = "postgres"
	cfg.DB.DSN = "host=localhost user=postgres dbname=apidoc"
	cfg.Backup.Enabled = true
	cfg.Backup.IntervalMinutes = 60
	cfg.Backup.Dir = filepath.Join(dir, "backups")
	cfg.Backup.PgDumpPath = script
	ctx, cancel := context.WithCancel(context.Background())
	wait := StartBackup(ctx, nil, cfg)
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
	if len(names) == 0 {
		t.Fatal("startup PostgreSQL backup did not appear")
	}
	st := CurrentBackupStatus()
	if !st.Available || st.LastSuccess.IsZero() {
		t.Fatalf("status = %+v, want available with LastSuccess set", st)
	}
}

// TestPgConnParamsAndEnv 校验 libpq key=value 与 URI DSN 解析、环境覆盖与口令脱敏。
func TestPgConnParamsAndEnv(t *testing.T) {
	kv := `host=db.local port=5432 user=u password='p a ss\'x' dbname=apidoc sslmode=disable TimeZone=UTC`
	params, err := pgConnParams(kv)
	if err != nil {
		t.Fatalf("pgConnParams kv: %v", err)
	}
	wantKV := map[string]string{
		"host": "db.local", "port": "5432", "user": "u", "password": "p a ss'x",
		"dbname": "apidoc", "sslmode": "disable", "TimeZone": "UTC",
	}
	for k, want := range wantKV {
		if params[k] != want {
			t.Fatalf("kv param %s = %q, want %q", k, params[k], want)
		}
	}

	uri := "postgres://u:p%40ss@db.local:5433/apidoc?sslmode=require&connect_timeout=5"
	params, err = pgConnParams(uri)
	if err != nil {
		t.Fatalf("pgConnParams uri: %v", err)
	}
	wantURI := map[string]string{
		"host": "db.local", "port": "5433", "user": "u", "password": "p@ss",
		"dbname": "apidoc", "sslmode": "require", "connect_timeout": "5",
	}
	for k, want := range wantURI {
		if params[k] != want {
			t.Fatalf("uri param %s = %q, want %q", k, params[k], want)
		}
	}

	// 覆盖宿主环境里的 PGHOST，且口令只出现在环境变量里。
	t.Setenv("PGHOST", "evil.example")
	env, err := pgToolEnv(uri)
	if err != nil {
		t.Fatalf("pgToolEnv: %v", err)
	}
	hosts := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "PGHOST=") {
			hosts++
			if kv != "PGHOST=db.local" {
				t.Fatalf("PGHOST not overridden: %q", kv)
			}
		}
	}
	if hosts != 1 {
		t.Fatalf("PGHOST entries = %d, want 1", hosts)
	}
	if !strings.Contains(strings.Join(env, "\n"), "PGPASSWORD=p@ss") {
		t.Fatal("PGPASSWORD missing from tool env")
	}
	if msg := redactDSNSecrets("auth failed for password p@ss", uri); strings.Contains(msg, "p@ss") {
		t.Fatalf("password not redacted: %s", msg)
	}
	if _, err := pgConnParams("host=localhost broken"); err == nil {
		t.Fatal("malformed DSN must be rejected")
	}
}
