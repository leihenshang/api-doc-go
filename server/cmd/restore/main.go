package main

// restore 用一份 SQLite 备份替换当前数据库，用于误覆盖 / 数据损坏后的回滚。
// 运行前必须先停止服务端；恢复前的当前数据库会另存到 <db>.before-restore-<时间>。
//
// 用法：
//   go run ./cmd/restore -backup data/backups/20261222-030000.000000000-apidoc.db -db data/apidoc.db

import (
	"flag"
	"log"

	"apidoc/internal/job"
)

func main() {
	backup := flag.String("backup", "", "备份文件路径（必填，SQLite 备份，如 data/backups/*-apidoc.db）")
	db := flag.String("db", "data/apidoc.db", "当前 SQLite 数据库路径")
	force := flag.Bool("force", false, "忽略 <db>.running 标记（确认服务端已停止或标记已过期时）")
	flag.Parse()
	if *backup == "" {
		log.Fatalf("用法: restore -backup <备份文件> [-db data/apidoc.db] [-force]（请先停止服务端）")
	}
	saved, err := job.RestoreSQLiteForce(*db, *backup, *force)
	if err != nil {
		log.Fatalf("restore failed: %v", err)
	}
	if saved == "" {
		log.Printf("restored %s from %s (no previous database to back up)", *db, *backup)
		return
	}
	log.Printf("restored %s from %s; previous database saved at %s", *db, *backup, saved)
}
