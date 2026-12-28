package model

// Project 对应项目表 project。
// title 仅在「未删除」项目中唯一（局部唯一索引 uk_project_title），
// 这样软删除后的项目名称可被新项目复用，不会出现列表里看不到却无法新建的情况。
type Project struct {
	BaseModel
	Title       string `gorm:"column:title;size:100;not null;uniqueIndex:uk_project_title,where:is_deleted = 0" json:"title"`
	Description string `gorm:"column:description;size:500" json:"description"`
	Version     string `gorm:"column:version;size:100" json:"version"`
	Type        string `gorm:"column:type;size:100" json:"type"`
	// ClientWriteEnabled 关闭后 /api/sync/push 一律 rejected.readonly（S14）。
	ClientWriteEnabled *bool `gorm:"column:client_write_enabled;not null;default:true" json:"client_write_enabled"`
	// Defaults 集合级公共请求头/认证（JSON 文本，形如 {"headers":[{name,value,enabled}],"auth":{...}}）。
	// 服务端是唯一权威（客户端只读镜像）：客户端发送时在「请求未覆盖」的前提下套用。
	Defaults string `gorm:"column:defaults;type:text" json:"defaults"`
	// MCPMode 项目级 MCP 访问权限：0=读写（默认）、1=只读、2=关闭（读写工具均不可用）。
	MCPMode int8 `gorm:"column:mcp_mode;not null;default:0" json:"mcp_mode"`
}

// 项目级 MCP 访问权限取值（project.mcp_mode）。
const (
	ProjectMCPReadWrite int8 = 0 // 读写（默认）
	ProjectMCPReadOnly  int8 = 1 // 只读：写入工具被拒（READ_ONLY）
	ProjectMCPOff       int8 = 2 // 关闭：读写工具均被拒（READ_ONLY）
)

// IsValidProjectMCPMode 判断项目级 MCP 权限取值是否合法。
func IsValidProjectMCPMode(mode int8) bool {
	return mode == ProjectMCPReadWrite || mode == ProjectMCPReadOnly || mode == ProjectMCPOff
}

// TableName 指定表名。
func (Project) TableName() string { return "project" }
