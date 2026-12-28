// 用户/鉴权接口。
import type { ApiResponse } from '@/types/api'
import type { CreateTokenResp, LoginResult, MCPCallLog, Page, Project, User, UserToken } from '@/types/entities'
import { del, get, post, put } from './http'

export interface LoginPayload {
    name: string
    pwd: string
}

export function login(payload: LoginPayload): Promise<ApiResponse<LoginResult>> {
    return post<LoginResult>('/user/login', payload)
}

export function register(payload: {
    name: string
    pwd: string
    re_pwd: string
    email?: string
    nick_name?: string
}): Promise<ApiResponse<User>> {
    return post<User>('/user/register', payload)
}

/** 注册前查重：keyword 是否已被用户名/邮箱/昵称占用。 */
export function checkRepeat(keyword: string): Promise<ApiResponse<{ repeated: boolean }>> {
    return get<{ repeated: boolean }>('/user/check-repeat', { keyword })
}

export function me(): Promise<ApiResponse<User>> {
    return get<User>('/user/me')
}

export function listUsers(params: { keyword?: string; page_num?: number; page_size?: number; manage?: number }): Promise<ApiResponse<Page<User>>> {
    return get<Page<User>>('/user/list', params)
}

/** 更新资料；id 省略（undefined/0）表示改自己（后端按当前登录用户回退）。 */
export function updateProfile(id: number | undefined, payload: Record<string, unknown>): Promise<ApiResponse<User>> {
    return put<User>(`/user/profile${id ? `?id=${id}` : ''}`, payload)
}

export function updatePwd(payload: { old_pwd: string; pwd: string; re_pwd: string }): Promise<ApiResponse<null>> {
    return put<null>('/user/password', payload)
}

// ---- 个人访问令牌（PAT，S7）：供桌面客户端同步鉴权；明文仅创建时返回一次。 ----

/** 创建 PAT。days=0 表示不过期；scopes 为 sync / mcp / all / *（* 表示全部权限）。 */
export function createToken(payload: { name: string; scopes?: string; days?: number }): Promise<ApiResponse<CreateTokenResp>> {
    return post<CreateTokenResp>('/user/token', payload)
}

/** 我的 PAT 列表。 */
export function listTokens(): Promise<ApiResponse<UserToken[]>> {
    return get<UserToken[]>('/user/token')
}

/** 查看本人 PAT 明文（服务端解密；旧令牌密文为空会报错）。 */
export function revealToken(id: number): Promise<ApiResponse<{ token: string }>> {
    return get<{ token: string }>('/user/token/reveal', { id })
}

/** 删除指定 PAT（物理删除，不可恢复；客户端将无法再用它同步）。 */
export function deleteToken(id: number): Promise<ApiResponse<null>> {
    return del<null>('/user/token', { id })
}

/** 确保并返回本人默认 MCP 令牌（无则自动创建，作用域 *）。首次创建返回明文。 */
export function ensureMCPToken(): Promise<ApiResponse<CreateTokenResp>> {
    return post<CreateTokenResp>('/user/token/mcp/ensure', undefined)
}

/** 重新生成本人默认 MCP 令牌（旧 MCP 令牌失效，返回新明文）。 */
export function regenerateMCPToken(): Promise<ApiResponse<CreateTokenResp>> {
    return post<CreateTokenResp>('/user/token/mcp/regenerate', undefined)
}

/** 我负责（拥有）的项目及其 MCP 访问权限（mcp_mode：0 读写 / 1 只读 / 2 关闭）。 */
export function listOwnedProjects(): Promise<ApiResponse<Project[]>> {
    return get<Project[]>('/user/mcp/projects')
}

/** 按项目设置 MCP 访问权限（mcp_mode：0 读写 / 1 只读 / 2 关闭）。 */
export function setProjectMCPMode(payload: { project_id: number; mcp_mode: number }): Promise<ApiResponse<Project>> {
    return put<Project>('/user/mcp/project', payload)
}

/** MCP 调用记录过滤条件（不传 token_id 为全部令牌；ok 缺省不过滤）。 */
export interface MCPLogQuery {
    token_id?: number
    group?: string
    tool?: string
    ok?: number
    page_num?: number
    page_size?: number
}

/** 分页查询当前用户的 MCP 调用记录。 */
export function listMCPLogs(params: MCPLogQuery): Promise<ApiResponse<Page<MCPCallLog>>> {
    return get<Page<MCPCallLog>>('/user/mcp/logs', params as Record<string, unknown>)
}

// ---- 根管理员：用户管理与集合权限管理（仅超管可用） ----

/** 直接创建用户（不走注册，口令由根管理员设定）。 */
export function adminCreateUser(payload: {
    name: string
    pwd: string
    nick_name?: string
    email?: string
    type?: number
}): Promise<ApiResponse<User>> {
    return post<User>('/user/admin/create', payload)
}

/** 重置指定用户口令。 */
export function adminResetUserPwd(userId: number, pwd: string): Promise<ApiResponse<null>> {
    return post<null>('/user/admin/reset-pwd', { user_id: userId, pwd })
}

/** 删除用户（软删，不可自删）。 */
export function adminDeleteUser(userId: number): Promise<ApiResponse<null>> {
    return del<null>('/user/admin', { id: userId })
}

/** 全站用户 × 项目权限矩阵。 */
export function adminPermissionOverview(): Promise<ApiResponse<import('@/types/entities').PermissionOverview>> {
    return get<import('@/types/entities').PermissionOverview>('/user/admin/permissions')
}

/** 某用户的全部项目权限清单。 */
export function adminUserProjectPerms(userId: number): Promise<ApiResponse<import('@/types/entities').UserProjectPerm[]>> {
    return get<import('@/types/entities').UserProjectPerm[]>('/user/admin/perms', { id: userId })
}

/** 设置某用户在某项目的集合权限（permission=0 表示移除成员）。 */
export function adminSetUserProjectPerm(payload: {
    user_id: number
    project_id: number
    permission: number
    is_leader?: number
}): Promise<ApiResponse<null>> {
    return post<null>('/user/admin/perm', payload)
}
