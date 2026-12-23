// 消息 / 通知 / 日志 / 同步活动 / 文件接口。
import type { ApiResponse } from '@/types/api';
import type { Notification, OpLog, Page, SyncActivityItem } from '@/types/entities';
import http, { get, post } from './http';

// ---- 文件上传 ----
export function uploadImg(file: File): Promise<ApiResponse<{ id: number; url: string }>> {
    const fd = new FormData()
    fd.append('file', file)
    return http.post<ApiResponse<{ id: number; url: string }>>('/file/upload', fd).then((r) => r.data)
}

// ---- 消息 / 通知 ----
export function sendMessage(payload: { receive_source: string; send_type?: number }): Promise<ApiResponse<null>> {
    return post<null>('/message/send', payload)
}
export function listNotifications(params: { page_num?: number; page_size?: number }): Promise<ApiResponse<Page<Notification>>> {
    return get<Page<Notification>>('/notification', params)
}
export function markNotificationRead(id: number): Promise<ApiResponse<null>> {
    return post<null>('/notification/read', { id })
}

// ---- 操作日志 ----
export function listLogs(params: { project_id: number; object_id?: number; type?: number; page_num?: number; page_size?: number }): Promise<ApiResponse<Page<OpLog>>> {
    return get<Page<OpLog>>('/operation-log', params)
}

// ---- 同步活动 ----
export function listSyncActivity(params: { project_id: number; limit?: number }): Promise<ApiResponse<SyncActivityItem[]>> {
    return get<SyncActivityItem[]>('/sync/activity', params)
}
