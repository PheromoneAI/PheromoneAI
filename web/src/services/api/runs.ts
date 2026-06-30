import { useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * Run 历史 / 详情 hooks（LogsTab + RunDetailDrawer 用）。
 *
 * 后端契约（add-web-agent-detail-tabs 新增 admin 侧 list/detail 端点）：
 * - GET  /api/agents/:name/runs           → RunListResponse（分页 + status/source 过滤 + created_at DESC）
 * - GET  /api/agents/:name/runs/:rid      → RunDetail（含 input/output/metadata + 事件流）
 *
 * cancel 走既有端点（add-run-cancel-mechanism）：
 * - POST /api/threads/:tid/runs/:rid/cancel（admin JWT + RequireAgentRole，沙盒取消用）
 *
 * 现有 gateway 侧只有 scoped 单条 GET /api/v1/agents/:id/runs/:rid（Bearer 域），
 * admin Web 侧无 list，本 change 在 agent handler 补 list/detail。
 */

const runsKey = (name: string) => ['runs', name] as const;

export interface RunListParams {
  status?: string;
  source?: string;
  page?: number;
  page_size?: number;
}

/** GET /api/agents/:name/runs — run 调用历史列表 */
export function useRunList(name: string | undefined, params: RunListParams = {}) {
  return useQuery<API.RunListResponse>({
    queryKey: [...runsKey(name ?? ''), 'list', params],
    queryFn: () =>
      api.get<API.RunListResponse>(`/api/agents/${name}/runs`, {
        status: params.status,
        source: params.source,
        page: params.page,
        page_size: params.page_size,
      }),
    enabled: !!name,
  });
}

/** GET /api/agents/:name/runs/:rid — run 详情（含事件流） */
export function useRunDetail(name: string | undefined, runID: string | undefined) {
  return useQuery<API.RunDetail>({
    queryKey: [...runsKey(name ?? ''), 'detail', runID ?? ''],
    queryFn: () => api.get<API.RunDetail>(`/api/agents/${name}/runs/${runID}`),
    enabled: !!name && !!runID,
  });
}

export { runsKey };
