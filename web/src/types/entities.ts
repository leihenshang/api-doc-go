// 领域实体类型，与后端 model 的 JSON 契约对齐（手工维护）。

export interface BaseEntity {
  id: number
  create_time: string
  update_time: string
}

export interface User extends BaseEntity {
  name: string
  email: string
  nick_name: string
  type: number
  state: number
  user_face: string
  mobile_number: string
  /** 界面语言偏好：''=未选择（前端按浏览器语言兜底）/ 'zh-CN' / 'en-US'。 */
  lang: string
}

export interface LoginResult {
  token: string
  user: User
}

export interface Project extends BaseEntity {
  title: string
  description: string
  version: string
  type: string
  /** 是否允许桌面客户端写入（S14）；false = 客户端只能拉取、推送被拒。 */
  client_write_enabled?: boolean | null
  /** 项目级 MCP 访问权限：0=读写（默认）、1=只读、2=关闭。 */
  mcp_mode?: number
}

export interface MemberView {
  user_id: number
  name: string
  nick_name: string
  is_leader: number
  permission: number
}

export interface Group extends BaseEntity {
  p_id: number
  project_id: number
  title: string
  priority: number
  type: number
}

export interface ApiDoc extends BaseEntity {
  project_id: number
  group_id: number
  group_id_second: number
  priority: number
  api_name: string
  protocol_type: string
  http_method_type: string
  url: string
  description: string
  http_request_header: string
  http_request_params: string
  http_return_type: string
  http_return_params: string
  http_return_sample: string
  develop_language?: string
  object_name?: string
  function_name?: string
  // 客户端富字段（同步过来，Web 只读展示；均为原始 JSON/文本串）
  http_request_body_type?: string
  http_request_body?: string
  http_request_body_form?: string
  http_request_body_descs?: string
  /** 请求体字段表格（[BodyField] 的 JSON 数组串；客户端「生成数据表格」维护，Web 只读转可编辑） */
  http_request_body_fields?: string
  /** API 概述（纯文本一句话），随 form 原样回传 */
  http_request_summary?: string
  http_auth?: string
  request_settings?: string
  http_script?: string
  script_asserts?: string
  http_return_content_type?: string
  /** 生命周期：1=草稿 2=已发布 3=已废弃（RM-04）。 */
  status?: number
  version?: string
  deprecated_at?: string | null
}

// ---- 接口/文档历史快照（RM-05） ----

export interface RevisionItem {
  id: number
  revision: number
  action: 'create' | 'update' | 'restore' | string
  /** 来源入口：web（Web 保存/回滚）或 sync（客户端同步写入）。 */
  source?: 'web' | 'sync' | string
  /** 同步来源设备名（source=sync 时有值）。 */
  device?: string
  actor_id: number
  create_time: string
}

export interface FieldDiff {
  field: string
  label: string
  before: unknown
  after: unknown
}

export interface RevisionDiff {
  revision: RevisionItem
  fields: FieldDiff[]
}

// ---- 同步活动（change_log 视角） ----
export interface SyncActivityItem {
  id: number
  project_id: number
  create_time: string
  actor_id: number
  actor_name: string
  device: string
  entity_type: string
  entity_uid: string
  op: string
  sync_op_id?: string
  result: string
}

// ---- 契约校验（RM-08） ----

export interface ContractEndpoint {
  method: string
  path: string
}

export interface ContractChange {
  method: string
  path: string
  param: string
  in: string
  kind: 'param_added' | 'param_removed' | 'required_changed' | 'type_changed' | string
  before: string
  after: string
  breaking: boolean
}

export interface ContractDiffResult {
  added: ContractEndpoint[]
  removed: ContractEndpoint[]
  changes: ContractChange[]
  breaking_count: number
}

export interface DocItem extends BaseEntity {
  user_id: number
  project_id: number
  group_id: number
  title: string
  content: string
  /** 文档图标：上传图片 URL 或 emoji（空则用默认图标）。 */
  icon: string
  view_count: number
  like_count: number
  is_top: number
  priority: number
}

/** 分享链接：免登录只读入口（token 可随时失效、可设有效期）。 */
export interface ShareLink extends BaseEntity {
  project_id: number
  user_id: number
  token: string
  remark: string
  expire_time: string | null
  /** 是否允许访客在只读分享页导出 Markdown（1 允许 / 0 禁止）。 */
  allow_export: number
}

/** 分享页数据（无权限/日志等内部字段）。 */
export interface ShareView {
  project: { id: number; title: string; description: string; version: string }
  groups: Group[]
  apis: ApiDoc[]
  docs: DocItem[]
  remark: string
  expire_time: string | null
  /** 是否允许访客在只读分享页导出 Markdown（1 允许 / 0 禁止）。 */
  allow_export: number
}

export interface FieldMapping extends BaseEntity {
  project_id: number
  field: string
  type: string
  description: string
}

/** 项目级环境：项目变量的取值维度（dev/test/prod）。 */
export interface VariableEnv extends BaseEntity {
  project_id: number
  name: string
  description: string
  color: string
  /** 是否项目默认环境（1 默认 / 0 普通）。 */
  is_default: number
  priority: number
}

/** 变量（三级共用）：scope 1 请求级 / 2 项目级（env_id=0 通用、>0 环境）/ 3 分组级（group_id）。 */
export interface Variable extends BaseEntity {
  scope: number
  project_id: number
  api_id: number
  env_id: number
  /** 仅分组变量（scope=3）非 0：所属目录分组 id。 */
  group_id: number
  name: string
  /** 敏感值（is_secret=1）在列表与解析结果中为掩码。 */
  value: string
  description: string
  is_secret: number
  has_value: boolean
  enabled: number
  priority: number
}

/** 解析结果项：变量 + 生效来源。 */
export interface ResolveItem extends Variable {
  source: 'request' | 'project' | 'folder'
}

/** 接口列表的变量徽标统计。 */
export interface VarSummary {
  defined: string[]
  undefined: string[]
  request_count: number
  undefined_count: number
}

/** 环境删除前预检结果（variables 为引用该环境的变量，blocked 表示禁止删除）。 */
export interface EnvRefs {
  env: { id: number; name: string; is_default: number }
  variables: Variable[]
  blocked: boolean
}

export interface Notification extends BaseEntity {
  title: string
  content: string
  send_type: number
  receiver: number
  read: number
}

export interface OpLog extends BaseEntity {
  user_id: number
  action: string
  content: string
  object_id: number
  type: number
  project_id: number
}

/** 接口请求/返回参数行（键名与后端字段映射 applyFieldMapping 约定一致）。 */
export interface ApiParam {
  fieldName: string
  type: string
  required?: boolean
  description: string
  example?: string
  /**
   * 行级启用位（客户端 `KV.enabled` 的同步形态）：缺省 = 启用，只有显式 false 才停用。
   * 停用的行不参与调试发送、文档导出与 OpenAPI，但本页仍展示（可再次勾选）。
   */
  enabled?: boolean
}

/** 接口请求头行。 */
export interface ApiHeader {
  name: string
  value: string
  description?: string
  /** 行级启用位，语义同 ApiParam.enabled（缺省 = 启用）。 */
  enabled?: boolean
}

/** 在线调试的请求头 / 查询参数 / 表单行。 */
export interface ProxyKV {
  name: string
  value: string
  enabled?: boolean
}

/** 在线调试认证配置（与客户端集合 auth 的 JSON 形态对齐）。 */
export interface ProxyAuth {
  type: string
  username?: string
  password?: string
  token?: string
  key?: string
  value?: string
  in?: string
}

/** 在线调试请求体表单行（客户端 bodyForm 的超集）。 */
export interface ProxyFormRow {
  name?: string
  value?: string
  enabled?: boolean
  description?: string
  type?: string
}

/** 在线调试请求：服务端负责变量渲染、SSRF 校验与审计。 */
export interface ProxySendReq {
  project_id: number
  api_id?: number
  env_id?: number
  method: string
  url: string
  headers?: ProxyKV[]
  query?: ProxyKV[]
  body_type?: string
  body?: string
  form?: ProxyKV[]
  auth?: ProxyAuth | null
}

/** 在线调试响应头（保留重复项）。 */
export interface ProxyHeader {
  name: string
  value: string
}

/** 在线调试响应。 */
export interface ProxySendResp {
  status: number
  status_text: string
  headers: ProxyHeader[]
  body: string
  content_type: string
  duration_ms: number
  size: number
  truncated: boolean
  final_url: string
}

/** 个人访问令牌（PAT，S7）：服务端只存 hash，明文仅创建时返回一次。 */
export interface UserToken {
  id: number
  name: string
  /** 作用域：sync / mcp / all / *（* 为全部权限）。 */
  scopes: string
  expire_at: string
  last_used: string
  revoked: number
  create_time: string
}

/** MCP 调用记录（按令牌归属用户隔离，不记录参数与返回正文）。 */
export interface MCPCallLog {
  id: number
  user_id: number
  token_id: number
  tool_name: string
  group_name: string
  /** 1 成功 / 0 失败 */
  ok: number
  /** 1 只读工具 / 0 写入类工具 */
  is_readonly: number
  duration_ms: number
  create_time: string
}

/** 创建 PAT 的返回：token 为明文（仅此一次可见）。 */
export interface CreateTokenResp {
  token: string
  info: UserToken
}

/** 列表分页结果（与后端 page.Result 对齐）。 */
export interface Page<T> {
  items: T[]
  total: number
  pageNum: number
  pageSize: number
  pageTotal: number
}

// ---- 根管理员：集合权限管理 ----

/** 权限矩阵中的用户列（可被分配集合权限的普通用户 / 管理员；不含超级管理员）。 */
export interface PermissionUser {
  id: number
  name: string
  nick_name: string
  type: number
  state: number
}

/** 权限矩阵中的项目行（含负责人与成员数）。 */
export interface PermissionProject {
  id: number
  title: string
  leader_id: number
  leader_name: string
  member_count: number
}

/** 一格授权：user × project → 权限位与负责人标记（带用户显示名）。 */
export interface PermissionGrant {
  user_id: number
  user_name: string
  nick_name: string
  user_type: number
  project_id: number
  permission: number
  is_leader: number
}

/** 全站权限矩阵（GET /user/admin/permissions）。 */
export interface PermissionOverview {
  users: PermissionUser[]
  projects: PermissionProject[]
  grants: PermissionGrant[]
}

/** 某用户在某项目的权限条目（GET /user/admin/perms）。 */
export interface UserProjectPerm {
  project_id: number
  project_name: string
  is_leader: number
  permission: number
}
