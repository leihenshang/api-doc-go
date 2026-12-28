package model

import (
	"time"

	syncapi "github.com/leihenshang/api-doc-go-share/syncapi"
)

// 同步实体类型（change_log.entity_type / sync ops.type）：真源在共享 syncapi，
// 这里只保留服务端惯用名，避免与共享协议各写一份字面量。
const (
	SyncTypeGroup        = syncapi.TypeGroup
	SyncTypeAPI          = syncapi.TypeAPI
	SyncTypeDoc          = syncapi.TypeDoc
	SyncTypeDefaults     = syncapi.TypeDefaults
	SyncTypeExample      = syncapi.TypeExample
	SyncTypeVarEnv       = syncapi.TypeVarEnv
	SyncTypeVariable     = syncapi.TypeVariable
	SyncTypeFieldMapping = syncapi.TypeFieldMapping
)

// 同步操作。
const (
	SyncOpUpsert = syncapi.OpUpsert
	SyncOpDelete = syncapi.OpDelete
)

// Syncable 同步相关列：客户端 uid 与条目版本（= 最近一次 change_log.id）。
// 注意：嵌入到各实体时必须改 uniqueIndex 名（sqlite 全库索引名唯一），
// 故此类型只放字段定义，索引 tag 由各实体自己写。
type Syncable struct {
	ExtUID       string `gorm:"column:ext_uid;size:64" json:"ext_uid"`
	LastChangeID int64  `gorm:"column:last_change_id;not null;default:0" json:"last_change_id"`
}

// ChangeLog 变更流水：只存指针（谁在何时改了哪个条目），项目级游标即 change_log.id。
type ChangeLog struct {
	ID         int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	ProjectID  uint64    `gorm:"column:project_id;not null;index" json:"project_id"`
	EntityType string    `gorm:"column:entity_type;size:20;not null" json:"entity_type"`
	ExtUID     string    `gorm:"column:ext_uid;size:64;not null;index" json:"ext_uid"`
	Op         string    `gorm:"column:op;size:10;not null" json:"op"`
	Actor      uint64    `gorm:"column:actor;not null;default:0" json:"actor"`
	Device     string    `gorm:"column:device;size:100;not null;default:''" json:"device"`
	CreateTime time.Time `gorm:"column:create_time;autoCreateTime" json:"create_time"`
}

// TableName 指定表名。
func (ChangeLog) TableName() string { return "change_log" }

// SyncOp push 幂等键：同一 op_id 只处理一次，重复调用返回上次结果。
type SyncOp struct {
	// 幂等键按项目隔离：不同项目复用同一个客户端 UID/op_id 时不能互相命中缓存。
	OpID       string    `gorm:"primaryKey;size:64" json:"op_id"`
	ProjectID  uint64    `gorm:"primaryKey;column:project_id;not null;index" json:"project_id"`
	Status     string    `gorm:"column:status;size:20;not null" json:"status"`
	ItemRev    int64     `gorm:"column:item_rev;not null;default:0" json:"item_rev"`
	Reason     string    `gorm:"column:reason;size:200;not null;default:''" json:"reason"`
	CreateTime time.Time `gorm:"column:create_time;autoCreateTime" json:"create_time"`
}

// TableName 指定表名。
func (SyncOp) TableName() string { return "sync_op" }

// UserToken PAT（个人访问令牌）：客户端长期在线用，可删除。
type UserToken struct {
	BaseModel
	UserID    uint64 `gorm:"column:user_id;not null;index" json:"user_id"`
	Name      string `gorm:"column:name;size:100;not null" json:"name"`
	TokenHash string `gorm:"column:token_hash;size:128;not null;uniqueIndex:uk_token_hash" json:"-"`
	// TokenCipher PAT 明文经 AES-256-GCM 加密后的密文（S15）；为空表示旧令牌，无法回显明文。
	TokenCipher string    `gorm:"column:token_cipher;size:512;not null;default:''" json:"-"`
	Scopes      string    `gorm:"column:scopes;size:200;not null;default:''" json:"scopes"`
	ExpireAt    time.Time `gorm:"column:expire_at" json:"expire_at"`
	LastUsed    time.Time `gorm:"column:last_used" json:"last_used"`
	Revoked     int8      `gorm:"column:revoked;not null;default:0" json:"revoked"`
}

// TableName 指定表名。
func (UserToken) TableName() string { return "user_token" }

// MCP 调用记录状态（mcp_call_log.ok / is_readonly）。
const (
	MCPCallFailed  int8 = 0
	MCPCallOK      int8 = 1
	MCPCallIsRead  int8 = 1
	MCPCallNotRead int8 = 0
)

// MCPCallLog MCP 调用记录：每次 /mcp 请求（协议方法或 tools/call）的审计摘要。
// 不记录参数与返回正文，避免把令牌/敏感值落进审计表。
type MCPCallLog struct {
	ID         uint64    `gorm:"primaryKey;autoIncrement" json:"id"`
	UserID     uint64    `gorm:"column:user_id;not null;index" json:"user_id"`
	TokenID    uint64    `gorm:"column:token_id;not null;index" json:"token_id"`
	ToolName   string    `gorm:"column:tool_name;size:100;not null;default:''" json:"tool_name"`
	GroupName  string    `gorm:"column:group_name;size:20;not null;default:''" json:"group_name"`
	OK         int8      `gorm:"column:ok;not null;default:0" json:"ok"`
	ReadOnly   int8      `gorm:"column:is_readonly;not null;default:0" json:"is_readonly"`
	DurationMs int64     `gorm:"column:duration_ms;not null;default:0" json:"duration_ms"`
	CreateTime time.Time `gorm:"column:create_time;autoCreateTime" json:"create_time"`
}

// TableName 指定表名。
func (MCPCallLog) TableName() string { return "mcp_call_log" }
