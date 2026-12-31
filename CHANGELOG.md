# Changelog

## 未发布

- 修复：`POST /api/project/member` 对已是活跃成员的账号只复活记录、忽略新的权限位，权限管理里改角色不生效；现显式权限位（非 0）会更新成员权限（负责人不可借添加降权）
- 修复：同步实体 `ext_uid` 唯一索引为全库全局，两个项目（集合）使用相同客户端 UID 时第二个项目写入被唯一约束拒绝（表现为推送 `invalid`/新建失败）；新增迁移 `0033_ext_uid_project_scope`（sqlite/postgres），唯一索引改为按 `(project_id, ext_uid)` 隔离
- 修复：SQLite 未配置 `busy_timeout`/WAL 且事务以 deferred 模式先读后写，多用户并发推送时锁升级立即 `database is locked` 并被笼统归为 `rejected: invalid`（数据静默丢失）；`database.Open` 为 SQLite DSN 追加 `busy_timeout(10000)` + `journal_mode(WAL)` + `_txlock=immediate`
- 测试：新增成员权限更新、`ext_uid` 跨项目唯一性与 SQLite 并发写入回归用例
- 新增：根管理员「系统数据」页与接口（`GET /api/user/admin/system/export`、`POST /api/user/admin/system/import`）：全量业务表 + uploads 资源文件导出为 ZIP（`manifest.json` + `files/`，可 AES-256-GCM 加密），支持空库导入与 `replace` 清空覆盖（单事务、校验和校验、修正自增序列），兼容旧版 JSON 包导入，用于备份与 SQLite ↔ PostgreSQL 跨库迁移
- 新增：MCP JSON-RPC 端点 `POST /mcp`（PAT 鉴权，按令牌所属用户的项目权限调用）
- 新增：个人中心「MCP」tab：默认 MCP 令牌（作用域 `*`，眼睛图标显隐明文）、带 JSON 着色的配置示例一键复制、按「我负责的项目」设置 MCP 访问权限（主开关默认开启=读写/关闭=只读，另可关闭整个项目的 MCP；只读拒写、关闭拒读写）、MCP 调用记录查询（迁移 0032）
- 新增：分组变量（scope=3 + group_id），变量优先级与客户端对齐
- 新增：变量同步统一，接入共享库 v0.17.0
- 新增：项目概览支持导出文档（Markdown ZIP 包 / 单个 .md / .html）
- 新增：分享链接可配置是否允许访客导出 Markdown，支持就地查看与复制完整链接
- 新增：同步活动、修订来源与同步推送通知，管理员可删除全局变量并下发删除墓碑
- 新增：`/sync/state` 返回待拉取变更条数；SQLite 备份恢复命令与定时备份默认配置
- 新增：左栏可拖拽调宽/收起，全局搜索改为 Ctrl/Cmd+K 弹窗
- 变更：移除「备忘（Bug 管理）」功能
- 变更：请求参数与请求体分开存储（导入导出按新结构读写）
- 变更：顶栏与页签合并为单行布局，JSON 代码高亮，空态提示双栏排版
- 修复：同步幂等键按项目隔离，避免跨项目命中缓存（迁移 0025）
- 修复：删除接口时级联删除响应示例并下发删除流水
- 修复：MCP 权限判定顺序统一为「权限优先、项目模式其次」：非成员与权限不足先返回 `FORBIDDEN`，不再被 `READ_ONLY` 掩盖；按 id 定位的写工具同样先做权限预检
- 修复：MCP 跨项目归属校验：分组 `p_id`、接口/文档 `group_id`、变量 `group_id` 及 `resolve_variables` 的 `api_id`/`env_id` 必须属于目标项目；接口与变量不可经更新接口改挂到其它项目
- 修复：MCP 关闭项目不再通过 `list_projects` / `search` 返回；`check_project_access` 对非成员按契约返回 `permission=0`
- 修复：MCP `is_secret` 布尔参数被按整数解析导致敏感值以明文返回，现兼容布尔与 0/1
- 修复：MCP `get_doc` / `update_doc` 因守卫读写路径额外累加文档浏览量
- 修复：变量 `enabled=false` 创建时因 GORM 默认值回填落成启用状态
- 修复：列表与搜索关键词中的 LIKE 通配符未转义，`%` / `_` 会扩大匹配范围
- 修复：MCP 工具描述与实现不一致（`list_docs` / `list_apis` 实际为前缀过滤）
- 测试：新增 MCP 权限组合矩阵（身份 × 项目 `mcp_mode` × 读写删工具）、令牌与协议边界用例
- 修复：项目软删除后成员/管理员仍可读写其接口与文档、也能在已删项目下创建数据；权限校验统一校验项目存活
- 修复：导入覆盖（overwrite）只校验创建位即可清空项目，现追加删除位校验；导入落点分组须属于目标项目
- 修复：权限位取值未校验，`-1`/越界位可绕过权限判断；成员权限只接受 0~15 位掩码，负责人权限不可被降权
- 修复：项目负责人可直接退出导致项目无负责人，现要求先转让负责人
- 修复：普通成员经 `GET /api/share?reveal=1` 可拿到分享令牌明文，现需项目 update 位；前端同步隐藏相关按钮
- 修复：普通用户搜索仍命中已软删除项目的接口/文档（`MemberProjectIDs` 未过滤已删项目）
- 修复：代码片段/在线调试/`resolve_variables` 可传入其它项目的 `env_id` 解析，现校验环境归属
- 文档：更新 `api_code`/`api_curl`/`share_list`/`project_quit`/`doc_detail` 的权限与参数说明
- 测试：新增端到端权限矩阵（身份 × 项目状态 × 文档/请求查看 × 权限位掩码）
- 修复：分享链接长地址换行显示，不再截断
- 修复：全局搜索弹窗、用户菜单与顶栏样式问题
- 修复：恢复时检测运行标记并支持启动即备份

## 0.1.9  2026-11-20

- 发布：首个公开快照，与客户端 v0.1.9 配套
