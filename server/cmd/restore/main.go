package main

// restore 用一份备份替换当前数据库，用于误覆盖 / 数据损坏后的回滚。
// 运行前必须先停止服务端；恢复前的当前数据库（SQLite）会另存到 <db>.before-restore-<时间>。
// 支持：
//   - SQLite 备份（明文或 .enc 加密，BACKUP_ENCRYPT_KEY / -key-file 提供密钥）；
//   - PostgreSQL 备份（pg_dump 自定义格式 .dump，可加密；用 pg_restore 导入空库）。
//
// 用法：
//   go run ./cmd/restore -backup data/backups/20261222-030000.000000000-apidoc.db -db data/apidoc.db
//   BACKUP_ENCRYPT_KEY=... go run ./cmd/restore -backup data/backups/<加密备份> -db data/apidoc.db
//   go run ./cmd/restore -driver postgres -dsn 'host=... dbname=apidoc' -backup data/backups/<备份>.dump

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"apidoc/internal/job"
)

func main() {
	backup := flag.String("backup", "", "备份文件路径（必填，如 data/backups/<时间戳>-apidoc.db[.enc] 或 .dump[.enc]）")
	db := flag.String("db", "data/apidoc.db", "当前 SQLite 数据库路径（driver=sqlite）")
	driver := flag.String("driver", "sqlite", "数据库类型：sqlite（默认）或 postgres")
	dsn := flag.String("dsn", os.Getenv("DB_DSN"), "PostgreSQL 连接串（driver=postgres；默认取 DB_DSN）")
	force := flag.Bool("force", false, "忽略 <db>.running 标记（确认服务端已停止或标记已过期时）")
	keyFile := flag.String("key-file", "", "备份加密密钥文件路径（也可用环境变量 BACKUP_ENCRYPT_KEY）")
	pgRestore := flag.String("pg-restore", "", "pg_restore 可执行文件路径（默认从 PATH 查找）")
	flag.Parse()
	if *backup == "" {
		log.Fatalf("用法: restore -backup <备份文件> [-driver sqlite|postgres] [-db ...] [-dsn ...] [-key-file ...] [-force]（请先停止服务端）")
	}
	key, err := loadBackupKey(*keyFile)
	if err != nil {
		log.Fatalf("restore failed: %v", err)
	}
	switch strings.ToLower(strings.TrimSpace(*driver)) {
	case "", "sqlite":
		restoreSQLite(*db, *backup, key, *force)
	case "postgres":
		restorePostgres(*dsn, *backup, key, *pgRestore)
	default:
		log.Fatalf("restore failed: 不支持的 -driver %q（want sqlite|postgres）", *driver)
	}
}

// restoreSQLite 恢复 SQLite 并打印结果。
func restoreSQLite(dbPath, backupPath, key string, force bool) {
	saved, err := job.RestoreSQLiteWithKey(dbPath, backupPath, key, force)
	if err != nil {
		log.Fatalf("restore failed: %v", err)
	}
	if saved == "" {
		log.Printf("restored %s from %s (no previous database to back up)", dbPath, backupPath)
		return
	}
	log.Printf("restored %s from %s; previous database saved at %s", dbPath, backupPath, saved)
}

// restorePostgres 恢复 PostgreSQL 备份（目标库应为空库）。
func restorePostgres(dsn, backupPath, key, pgRestore string) {
	err := job.RestorePostgres(job.PostgresRestoreOptions{
		DSN: dsn, BackupPath: backupPath, EncryptKey: key, PgRestorePath: pgRestore,
	})
	if err != nil {
		log.Fatalf("restore failed: %v", err)
	}
	log.Printf("restored PostgreSQL database from %s", backupPath)
}

// loadBackupKey 读取备份加密密钥：-key-file 优先，其次 BACKUP_ENCRYPT_KEY 环境变量。
// 密钥绝不打印到日志。
func loadBackupKey(path string) (string, error) {
	if p := strings.TrimSpace(path); p != "" {
		b, err := os.ReadFile(p)
		if err != nil {
			return "", fmt.Errorf("读取密钥文件: %w", err)
		}
		key := strings.TrimSpace(string(b))
		if key == "" {
			return "", fmt.Errorf("密钥文件为空: %s", p)
		}
		return key, nil
	}
	return strings.TrimSpace(os.Getenv("BACKUP_ENCRYPT_KEY")), nil
}
