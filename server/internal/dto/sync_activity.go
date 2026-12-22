package dto

import "time"

// SyncActivityItem 同步活动条目：最近的项目变更/同步操作（来源 change_log）。
type SyncActivityItem struct {
	ID         int64     `json:"id"` // change_log.id
	ProjectID  uint64    `json:"project_id"`
	CreateTime time.Time `json:"create_time"`
	ActorID    uint64    `json:"actor_id"`
	// ActorName 操作者用户名；用户已删除或查不到时为空。
	ActorName string `json:"actor_name"`
	// Device 设备名（change_log.device：设备名，缺省回落设备 ID；Web 写入为 "web"）。
	Device     string `json:"device"`
	EntityType string `json:"entity_type"` // api / doc / group / ...
	EntityUID  string `json:"entity_uid"`  // 条目 ext_uid
	Op         string `json:"op"`          // upsert / delete
	// SyncOpID 对应 sync push 的幂等键（能关联到成功 sync_op 时才有值）。
	SyncOpID string `json:"sync_op_id,omitempty"`
	// Result 操作结果：change_log 行只会在写入成功时落库，故恒为 ok
	// （关联到 sync_op 时取该记录状态，同样为 ok）。
	Result string `json:"result"`
}
