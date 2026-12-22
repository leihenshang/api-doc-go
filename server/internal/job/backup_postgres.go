package job

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"apidoc/internal/config"
)

const (
	// pgDumpTool 默认从 PATH 查找的 pg_dump 名称。
	pgDumpTool = "pg_dump"
	// pgRestoreTool 默认从 PATH 查找的 pg_restore 名称。
	pgRestoreTool = "pg_restore"
	// pgCommandTimeout 单次 pg_dump/pg_restore 超时。
	pgCommandTimeout = 30 * time.Minute
	// maxToolStderr 错误输出最多保留的字节数。
	maxToolStderr = 4 * 1024
)

// pgEnvKeys 把连接参数映射为 libpq 环境变量：口令只走环境，不出现在命令行参数里
// （避免 `ps` 暴露）。未列出的 DSN 参数（如 gorm 的 TimeZone）被忽略。
var pgEnvKeys = map[string]string{
	"host":             "PGHOST",
	"hostaddr":         "PGHOSTADDR",
	"port":             "PGPORT",
	"user":             "PGUSER",
	"password":         "PGPASSWORD",
	"dbname":           "PGDATABASE",
	"sslmode":          "PGSSLMODE",
	"sslrootcert":      "PGSSLROOTCERT",
	"sslcert":          "PGSSLCERT",
	"sslkey":           "PGSSLKEY",
	"connect_timeout":  "PGCONNECT_TIMEOUT",
	"application_name": "PGAPPNAME",
	"options":          "PGOPTIONS",
}

// limitedBuffer 只保留前 maxToolStderr 字节的工具错误输出，避免刷屏拖垮内存。
type limitedBuffer struct {
	buf bytes.Buffer
}

// Write 实现 io.Writer，超出上限后丢弃后续内容但仍报告全部写入。
func (b *limitedBuffer) Write(p []byte) (int, error) {
	if remain := maxToolStderr - b.buf.Len(); remain > 0 {
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// String 返回去掉首尾空白的错误输出。
func (b *limitedBuffer) String() string {
	return strings.TrimSpace(b.buf.String())
}

// resolvePgDump 返回可执行的 pg_dump 路径与不可用原因（原因为空表示可用）。
// 配置 PgDumpPath 时按路径/名称查找；为空时从 PATH 查找。
func resolvePgDump(configured string) (path, reason string) {
	if p := strings.TrimSpace(configured); p != "" {
		if resolved, err := exec.LookPath(p); err == nil {
			return resolved, ""
		}
		return "", "未找到可执行的 pg_dump（请检查 BACKUP_PG_DUMP 配置或安装 postgresql-client）"
	}
	if resolved, err := exec.LookPath(pgDumpTool); err == nil {
		return resolved, ""
	}
	return "", "未找到 pg_dump（请安装 postgresql-client 或配置 BACKUP_PG_DUMP）"
}

// backupPostgres 用 pg_dump（自定义格式）生成 PostgreSQL 备份，按需加密后原子落盘。
func backupPostgres(cfg *config.Config) (string, error) {
	pgDump, reason := resolvePgDump(cfg.Backup.PgDumpPath)
	if reason != "" {
		return "", fmt.Errorf("backup: %s", reason)
	}
	base := time.Now().Format("20060102-150405.000000000") + backupPostgresSuffix
	return writeBackupAtomic(cfg.Backup.Dir, base, cfg.Backup.EncryptKey, func(tmp string) error {
		return runPgDump(pgDump, cfg.DB.DSN, tmp)
	})
}

// runPgDump 执行 pg_dump：参数用 exec.Command 逐个传递（无 shell），连接参数经环境变量，
// 输出为自定义格式（可用 pg_restore 恢复）。失败时清理半成品。
func runPgDump(pgDumpPath, dsn, outPath string) error {
	env, err := pgToolEnv(dsn)
	if err != nil {
		return fmt.Errorf("backup: 解析 PostgreSQL DSN: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), pgCommandTimeout)
	defer cancel()
	args := []string{"--format=custom", "--no-owner", "--no-privileges", "--file=" + outPath}
	var stderr limitedBuffer
	cmd := exec.CommandContext(ctx, pgDumpPath, args...)
	cmd.Env = env
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(outPath)
		return fmt.Errorf("backup: pg_dump 失败: %v: %s", err, redactDSNSecrets(stderr.String(), dsn))
	}
	return nil
}

// pgToolEnv 构造 pg 工具子进程环境：保留基础环境，用 DSN 解析结果覆盖对应 PG* 变量。
func pgToolEnv(dsn string) ([]string, error) {
	params, err := pgConnParams(dsn)
	if err != nil {
		return nil, err
	}
	overrides := make(map[string]string, len(params))
	for k, v := range params {
		if envKey, ok := pgEnvKeys[strings.ToLower(k)]; ok {
			overrides[envKey] = v
		}
	}
	base := os.Environ()
	env := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		if _, overridden := overrides[key]; overridden {
			continue
		}
		env = append(env, kv)
	}
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env, nil
}

// pgConnParams 把 libpq 连接串解析成参数表；支持 key=value 与 postgres:// URI 两种写法。
func pgConnParams(dsn string) (map[string]string, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, fmt.Errorf("DB_DSN 为空")
	}
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		return pgURIParams(dsn)
	}
	return pgKVParams(dsn)
}

// pgURIParams 解析 postgres://user:pass@host:port/db?sslmode=... 形式的 DSN。
func pgURIParams(dsn string) (map[string]string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, fmt.Errorf("解析 DSN URI: %w", err)
	}
	params := map[string]string{}
	if h := u.Hostname(); h != "" {
		params["host"] = h
	}
	if p := u.Port(); p != "" {
		params["port"] = p
	}
	if u.User != nil {
		if name := u.User.Username(); name != "" {
			params["user"] = name
		}
		if pw, ok := u.User.Password(); ok {
			params["password"] = pw
		}
	}
	if db := strings.TrimPrefix(u.Path, "/"); db != "" {
		params["dbname"] = db
	}
	for k, vals := range u.Query() {
		if len(vals) > 0 && vals[0] != "" {
			params[k] = vals[0]
		}
	}
	if len(params) == 0 {
		return nil, fmt.Errorf("DSN URI 不含任何连接参数")
	}
	return params, nil
}

// pgKVParams 解析 libpq key=value 连接串（支持单引号值与反斜杠转义）。
func pgKVParams(dsn string) (map[string]string, error) {
	params := map[string]string{}
	n := len(dsn)
	i := 0
	for i < n {
		for i < n && isDSNSpace(dsn[i]) {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && dsn[i] != '=' && !isDSNSpace(dsn[i]) {
			i++
		}
		if i >= n || dsn[i] != '=' {
			return nil, fmt.Errorf("DSN 语法错误（%q 后缺少 =）", dsn[start:i])
		}
		key := dsn[start:i]
		if key == "" {
			return nil, fmt.Errorf("DSN 语法错误（空键名）")
		}
		i++ // 跳过 '='
		val, next, err := pgKVValue(dsn, i)
		if err != nil {
			return nil, err
		}
		params[key] = val
		i = next
	}
	if len(params) == 0 {
		return nil, fmt.Errorf("DSN 不含任何连接参数")
	}
	return params, nil
}

// pgKVValue 从 pos 起读取一个 DSN 值，返回值和下一个参数起始位置。
func pgKVValue(dsn string, pos int) (string, int, error) {
	var b strings.Builder
	n := len(dsn)
	i := pos
	for i < n {
		c := dsn[i]
		switch {
		case c == '\\' && i+1 < n:
			b.WriteByte(dsn[i+1])
			i += 2
		case c == '\'':
			val, next, err := pgKVQuoted(dsn, i+1)
			if err != nil {
				return "", next, err
			}
			b.WriteString(val)
			i = next
		case isDSNSpace(c):
			return b.String(), i, nil
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), i, nil
}

// pgKVQuoted 读取单引号包裹的值（支持 \' 与 \\ 转义）。
func pgKVQuoted(dsn string, pos int) (string, int, error) {
	var b strings.Builder
	n := len(dsn)
	i := pos
	for i < n {
		if dsn[i] == '\\' && i+1 < n {
			b.WriteByte(dsn[i+1])
			i += 2
			continue
		}
		if dsn[i] == '\'' {
			return b.String(), i + 1, nil
		}
		b.WriteByte(dsn[i])
		i++
	}
	return "", i, fmt.Errorf("DSN 引号未闭合")
}

// isDSNSpace 判断是否 DSN 分隔空白。
func isDSNSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// redactDSNSecrets 把错误输出中可能出现的 DSN 口令替换为 ***。
func redactDSNSecrets(msg, dsn string) string {
	params, err := pgConnParams(dsn)
	if err != nil {
		return msg
	}
	if pw := params["password"]; pw != "" {
		msg = strings.ReplaceAll(msg, pw, "***")
	}
	return msg
}
