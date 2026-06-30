import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';
import { getJWT } from '@/utils/jwt';

/**
 * 评估运行服务端态 hooks。
 *
 * 后端契约：internal/eval/handler/{runs,sse,export,share}.go
 * - GET    /api/agents/:name/eval/runs                → { items, total, page, page_size }
 * - GET    /api/agents/:name/eval/runs/:rid           → { run, results[] }
 * - POST   /api/agents/:name/eval/runs/:rid/cancel    → 202 { eval_run_id, status }
 * - GET    /api/agents/:name/eval/runs/:rid/events    → SSE（见 useEvalProgress）
 * - GET    /api/agents/:name/eval/runs/:rid/export?format=json|csv
 * - GET    /api/agents/:name/eval/runs/:rid/report?format=markdown|html
 * - POST   /api/agents/:name/eval/runs/:rid/share     → { share_token, share_url, expires_at }
 *
 * 注意：eval_runs.status 用 completed 非 success。
 */

const evalRunsKey = (agentName: string, status?: string) =>
  ['eval', 'runs', agentName, status ?? 'all'] as const;
const evalRunKey = (agentName: string, rid: string) =>
  ['eval', 'run', agentName, rid] as const;

export interface ListEvalRunsParams {
  agentName: string;
  status?: string;
  page?: number;
  pageSize?: number;
}

/** GET /api/agents/:name/eval/runs — 运行列表 */
export function useEvalRuns(params: ListEvalRunsParams) {
  const { agentName, status, page = 1, pageSize = 20 } = params;
  return useQuery<API.EvalRunListResponse>({
    queryKey: [...evalRunsKey(agentName, status), page, pageSize],
    queryFn: () =>
      api.get<API.EvalRunListResponse>(
        `/api/agents/${agentName}/eval/runs`,
        { status, page, page_size: pageSize },
      ),
    enabled: !!agentName,
  });
}

/** GET /api/agents/:name/eval/runs/:rid — 运行详情（含 steps） */
export function useEvalRun(agentName: string | undefined, rid: string | undefined) {
  return useQuery<API.EvalRunDetail>({
    queryKey: evalRunKey(agentName ?? '', rid ?? ''),
    queryFn: () =>
      api.get<API.EvalRunDetail>(
        `/api/agents/${agentName}/eval/runs/${rid}`,
      ),
    enabled: !!agentName && !!rid,
  });
}

/** POST /api/agents/:name/eval/runs/:rid/cancel — 取消运行 */
export function useCancelEvalRun(agentName: string, rid: string | undefined) {
  const qc = useQueryClient();
  return useMutation<{ eval_run_id: string; status: string }, Error, void>({
    mutationFn: () =>
      api.post<{ eval_run_id: string; status: string }>(
        `/api/agents/${agentName}/eval/runs/${rid}/cancel`,
      ),
    onSuccess: () => {
      if (rid) qc.invalidateQueries({ queryKey: evalRunKey(agentName, rid) });
      qc.invalidateQueries({ queryKey: ['eval', 'runs', agentName] });
    },
  });
}

/** POST /api/agents/:name/eval/runs/:rid/share — 生成分享链接（admin only） */
export function useCreateEvalShare(agentName: string, rid: string | undefined) {
  return useMutation<API.EvalShareCreateResponse, Error, { password?: string }>({
    mutationFn: (body) =>
      api.post<API.EvalShareCreateResponse>(
        `/api/agents/${agentName}/eval/runs/${rid}/share`,
        body,
      ),
  });
}

/**
 * 导出 / 报告下载（非 JSON 格式走原生 fetch 取 Blob）。
 *
 * umi request 默认按 JSON 解析响应体，CSV / Markdown / HTML 文本会被误解析。
 * 这里用原生 fetch + Authorization header + file-saver 保存。
 *
 * @param agentName agent name
 * @param rid       eval run id
 * @param kind      'export' | 'report'
 * @param format    export: json|csv；report: markdown|html
 * @param filename  保存的文件名
 */
export async function downloadEvalArtifact(
  agentName: string,
  rid: string,
  kind: 'export' | 'report',
  format: string,
  filename: string,
): Promise<void> {
  const url = `/api/agents/${agentName}/eval/runs/${rid}/${kind}?format=${format}`;
  const headers: Record<string, string> = {};
  const token = getJWT();
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(url, { headers });
  if (!res.ok) {
    throw new Error(`下载失败（${res.status}）`);
  }
  const blob = await res.blob();
  const { saveAs } = await import('file-saver');
  saveAs(blob, filename);
}

export { evalRunsKey as evalRunsQueryKey, evalRunKey as evalRunQueryKey };
