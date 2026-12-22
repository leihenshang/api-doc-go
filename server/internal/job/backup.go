// Package job 后台任务。
package job

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"apidoc/internal/config"

	"gorm.io/gorm"
)

const (
	// defaultBackupRetention 未配置保留份数时的默认值（审核 H-13）。
	defaultBackupRetention = 7
	// backupSQLiteSuffix SQLite 备份文件名后缀（时间戳在前）。
	backupSQLiteSuffix = "-apidoc.db"
	// backupPostgresSuffix PostgreSQL pg_dump 自定义格式备份后缀。
	backupPostgresSuffix = "-apidoc.dump"
)

// backupFileSuffixes 轮转时识别的正式备份后缀（每种都可能有 .enc 加密版本）。
var backupFileSuffixes = []string{backupSQLiteSuffix, backupPostgresSuffix}

// BackupStatus 描述内置备份的运行状态，便于日志之外的运维查询（/api/health）。
type BackupStatus struct {
	// Enabled 配置是否开启备份。
	Enabled bool
	// Driver 当前数据库驱动。
	Driver string
	// Available 备份是否可用；PostgreSQL 缺少 pg_dump 时为 false。
	Available bool
	// Reason 不可用的原因（不含密钥等敏感信息）。
	Reason string
	// LastAttempt 最近一次备份尝试时间。
	LastAttempt time.Time
	// LastSuccess 最近一次成功时间。
	LastSuccess time.Time
	// LastFile 最近一次成功生成的备份文件路径。
	LastFile string
	// LastError 最近一次失败原因（仅内部查询，不对外暴露）。
	LastError string
}

var (
	backupStatusMu sync.RWMutex
	backupStatus   = BackupStatus{}
)

// CurrentBackupStatus 返回内置备份当前状态快照（并发安全）。
func CurrentBackupStatus() BackupStatus {
	backupStatusMu.RLock()
	defer backupStatusMu.RUnlock()
	return backupStatus
}

// setBackupStatus 在锁内更新备份状态。
func setBackupStatus(update func(s *BackupStatus)) {
	backupStatusMu.Lock()
	defer backupStatusMu.Unlock()
	update(&backupStatus)
}

// backupDriver 返回规范化的数据库驱动名（空值按默认 sqlite 处理）。
func backupDriver(cfg *config.Config) string {
	if cfg == nil || cfg.DB.Driver == "" {
		return "sqlite"
	}
	return cfg.DB.Driver
}

// StartBackup 按间隔生成一致性备份：SQLite 用 VACUUM INTO，PostgreSQL 用 pg_dump。
// 配置了 BACKUP_ENCRYPT_KEY 时备份落盘前用 AES-256-GCM 加密（.enc）。
// PostgreSQL 缺少 pg_dump 不会静默跳过：启动即告警并把状态标为「备份未启用」，
// 后台循环仍存活（安装 pg_dump 后下一轮自动恢复），随 ctx 结束而停止。
// 返回等待函数，供关停流程等待本轮备份收尾（审核 H-12）；未启用时返回空等待函数。
func StartBackup(ctx context.Context, db *gorm.DB, cfg *config.Config) (wait func()) {
	driver := backupDriver(cfg)
	if !cfg.Backup.Enabled {
		setBackupStatus(func(s *BackupStatus) {
			*s = BackupStatus{Enabled: false, Driver: driver, Reason: "备份未启用（BACKUP_ENABLED=false）"}
		})
		return func() {}
	}
	if driver != "sqlite" && driver != "postgres" {
		reason := fmt.Sprintf("内置备份不支持 driver=%s（仅 sqlite/postgres）", driver)
		log.Printf("backup: %s", reason)
		setBackupStatus(func(s *BackupStatus) {
			*s = BackupStatus{Enabled: true, Driver: driver, Reason: reason}
		})
		return func() {}
	}
	initBackupStatus(cfg, driver)
	interval := time.Duration(cfg.Backup.IntervalMinutes) * time.Minute
	if interval <= 0 {
		interval = time.Hour
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		// Take the first snapshot at startup: a process that restarts often
		// (or is stopped before the first tick) would otherwise never back up.
		runBackupRound(db, cfg, driver)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				runBackupRound(db, cfg, driver)
			}
		}
	}()
	return wg.Wait
}

// initBackupStatus 在启动时检查备份前置条件并写入状态；PostgreSQL 缺 pg_dump 时明确告警。
func initBackupStatus(cfg *config.Config, driver string) {
	reason := ""
	if driver == "postgres" {
		if _, why := resolvePgDump(cfg.Backup.PgDumpPath); why != "" {
			reason = why
			log.Printf("backup: 警告：PostgreSQL 备份未启用：%s（后台循环保留，安装 pg_dump 或配置 BACKUP_PG_DUMP 后自动恢复）", why)
		}
	}
	setBackupStatus(func(s *BackupStatus) {
		*s = BackupStatus{Enabled: true, Driver: driver, Available: reason == "", Reason: reason}
	})
}

// runBackupRound 执行一轮备份并更新状态；失败只记录日志，不终止循环。
func runBackupRound(db *gorm.DB, cfg *config.Config, driver string) {
	if driver == "postgres" {
		if _, reason := resolvePgDump(cfg.Backup.PgDumpPath); reason != "" {
			markBackupUnavailable(driver, reason)
			return
		}
	}
	path, err := backupOnceTo(db, cfg)
	markBackupAttempt(driver, path, err)
	if err != nil {
		log.Printf("backup: %v", err)
	}
}

// markBackupUnavailable 标记备份不可用；仅在状态变化时打日志，避免每轮刷屏。
func markBackupUnavailable(driver, reason string) {
	changed := false
	setBackupStatus(func(s *BackupStatus) {
		changed = s.Available || s.Reason != reason
		s.Enabled = true
		s.Driver = driver
		s.Available = false
		s.Reason = reason
	})
	if changed {
		log.Printf("backup: 备份未启用：PostgreSQL 缺少 pg_dump（%s）", reason)
	}
}

// markBackupAttempt 记录本轮备份结果。
func markBackupAttempt(driver, path string, err error) {
	now := time.Now()
	setBackupStatus(func(s *BackupStatus) {
		s.Enabled = true
		s.Driver = driver
		s.LastAttempt = now
		if err != nil {
			s.Available = false
			s.Reason = "最近一次备份失败，详见服务端日志"
			s.LastError = err.Error()
			return
		}
		s.Available = true
		s.Reason = ""
		s.LastSuccess = now
		s.LastFile = path
		s.LastError = ""
	})
}

// backupOnce 生成一次备份并按保留份数轮转（保留供测试与内部调用）。
func backupOnce(db *gorm.DB, cfg *config.Config) error {
	_, err := backupOnceTo(db, cfg)
	return err
}

// backupOnceTo 生成一次备份并轮转，返回本次备份文件路径。
func backupOnceTo(db *gorm.DB, cfg *config.Config) (string, error) {
	var path string
	var err error
	switch backupDriver(cfg) {
	case "postgres":
		path, err = backupPostgres(cfg)
	case "sqlite":
		path, err = backupSQLite(db, cfg)
	default:
		return "", fmt.Errorf("backup: 不支持的数据库驱动 %q", backupDriver(cfg))
	}
	if err != nil {
		return "", err
	}
	if perr := pruneBackups(cfg); perr != nil {
		// 轮转失败不影响本次备份已成功，仅记录。
		log.Printf("backup: prune: %v", perr)
	}
	log.Printf("backup: wrote %s", path)
	return path, nil
}

// backupSQLite 用 VACUUM INTO 生成一致性 SQLite 备份（审核 H-13），按需加密后原子落盘。
// 为什么不能直接复制活动库文件：已提交事务可能还在 -wal 里，直接复制会漏数据。
func backupSQLite(db *gorm.DB, cfg *config.Config) (string, error) {
	if db == nil {
		return "", fmt.Errorf("backup: 数据库连接为空")
	}
	base := time.Now().Format("20060102-150405.000000000") + backupSQLiteSuffix
	return writeBackupAtomic(cfg.Backup.Dir, base, cfg.Backup.EncryptKey, func(tmp string) error {
		return vacuumInto(db, tmp)
	})
}

// writeBackupAtomic 用 produce 生成明文临时备份，按需 AES-256-GCM 加密，收口权限 0600
// 后原子改名到 dir/base（加密时加 .enc）。任何一步失败都会清理临时文件，不留半成品，
// 也不把明文留在备份目录里。
func writeBackupAtomic(dir, base, encryptKey string, produce func(plainTmp string) error) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	plainTmp := filepath.Join(dir, "."+base+".plain.tmp")
	_ = os.Remove(plainTmp)
	defer func() { _ = os.Remove(plainTmp) }()
	if err := produce(plainTmp); err != nil {
		return "", err
	}
	if err := os.Chmod(plainTmp, 0o600); err != nil {
		return "", fmt.Errorf("backup: chmod: %w", err)
	}
	dst := filepath.Join(dir, base)
	if encryptKey != "" {
		dst += backupEncSuffix
	}
	outTmp := dst + ".tmp"
	_ = os.Remove(outTmp)
	if err := materializeBackup(plainTmp, outTmp, encryptKey); err != nil {
		_ = os.Remove(outTmp)
		return "", err
	}
	if err := os.Chmod(outTmp, 0o600); err != nil {
		_ = os.Remove(outTmp)
		return "", fmt.Errorf("backup: chmod: %w", err)
	}
	if err := os.Rename(outTmp, dst); err != nil {
		_ = os.Remove(outTmp)
		return "", fmt.Errorf("backup: rename: %w", err)
	}
	return dst, nil
}

// materializeBackup 把明文临时备份变为落盘前的 outTmp：有密钥时加密并删除明文，
// 无密钥时直接改名（保持 SQLite 明文备份的既有行为）。
func materializeBackup(plainTmp, outTmp, encryptKey string) error {
	if encryptKey == "" {
		if err := os.Rename(plainTmp, outTmp); err != nil {
			return fmt.Errorf("backup: rename: %w", err)
		}
		return nil
	}
	if err := encryptBackupFile(plainTmp, outTmp, encryptKey); err != nil {
		return err
	}
	// 明文临时文件已加密，立即删除，避免明文残留在备份目录。
	if err := os.Remove(plainTmp); err != nil {
		return fmt.Errorf("backup: 删除明文临时文件: %w", err)
	}
	return nil
}

// vacuumInto 让 SQLite 导出一致性快照到 path；失败时清理半成品。
func vacuumInto(db *gorm.DB, path string) error {
	_ = os.Remove(path) // VACUUM INTO 要求目标文件不存在
	if err := db.Exec("VACUUM INTO ?", path).Error; err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("backup: vacuum into: %w", err)
	}
	return nil
}

// pruneBackups 只保留最近 retention 份成功备份（文件名时间戳可直接字典序排序）。
func pruneBackups(cfg *config.Config) error {
	names, err := backupNames(cfg.Backup.Dir)
	if err != nil {
		return err
	}
	retention := cfg.Backup.Retention
	if retention <= 0 {
		retention = defaultBackupRetention
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i, name := range names {
		if i < retention {
			continue
		}
		if err := os.Remove(filepath.Join(cfg.Backup.Dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// backupNames 列出备份目录里的正式备份文件名：识别 SQLite/PostgreSQL 与 .enc 加密备份，
// 忽略 .tmp/.plain.tmp 等半成品。
func backupNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !isBackupFileName(e.Name()) {
			continue
		}
		names = append(names, e.Name())
	}
	return names, nil
}

// isBackupFileName 判断文件名是否是正式备份（含 .enc 变体）。
func isBackupFileName(name string) bool {
	for _, suffix := range backupFileSuffixes {
		if strings.HasSuffix(name, suffix) || strings.HasSuffix(name, suffix+backupEncSuffix) {
			return true
		}
	}
	return false
}
