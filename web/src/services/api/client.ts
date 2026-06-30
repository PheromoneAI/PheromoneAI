import { request } from '@umijs/max';

/**
 * 服务端态 hooks 的底层请求封装。
 *
 * Umi 4 的 request 插件基于 axios，JWT 注入 / 401 跳转 / 4xx-5xx message
 * 已在 src/app.tsx 的 request: RequestConfig 统一配置，这里只做轻量包装：
 * - 统一 GET query 传参
 * - Umi request<T> 已直接返回 Promise<T>（已解包 axios response）
 *
 * 注意：SSE 流式端点（沙盒 / eval 进度）不走这里，直接用 EventSource
 * 或 fetch+stream（见 src/hooks/useSSE.ts），Auth 头自行注入。
 */

export const api = {
  get<T>(url: string, params?: Record<string, unknown>): Promise<T> {
    return request<T>(url, { method: 'GET', params });
  },
  post<T>(url: string, data?: unknown): Promise<T> {
    return request<T>(url, { method: 'POST', data });
  },
  put<T>(url: string, data?: unknown): Promise<T> {
    return request<T>(url, { method: 'PUT', data });
  },
  patch<T>(url: string, data?: unknown): Promise<T> {
    return request<T>(url, { method: 'PATCH', data });
  },
  delete<T>(url: string): Promise<T> {
    return request<T>(url, { method: 'DELETE' });
  },
  /** multipart/form-data 文件上传（如 POST /api/uploads）。
   *  不手动设 Content-Type，由浏览器带 boundary。 */
  upload<T>(url: string, file: File, fieldName = 'file'): Promise<T> {
    const formData = new FormData();
    formData.append(fieldName, file);
    return request<T>(url, { method: 'POST', data: formData, requestType: 'form' });
  },
};

export default api;
