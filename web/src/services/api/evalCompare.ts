import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * 评估对比 hooks。
 *
 * 后端契约：internal/eval/handler/compare.go
 * - POST /api/agents/:name/eval/compare body { run_id_a, run_id_b } → Comparison (200)
 * - GET  /api/agents/:name/eval/compare/:cid → Comparison（10min 内存缓存）
 *
 * 鉴权：RequireAgentRole(read)。
 */

const evalCompareKey = (cid: string) => ['eval', 'compare', cid] as const;

/** POST /api/agents/:name/eval/compare — 发起对比，返回带 comparison_id 的完整结果。 */
export function useCompareEvalRuns(agentName: string) {
  return useMutation<API.EvalComparison, Error, { run_id_a: string; run_id_b: string }>({
    mutationFn: (body) =>
      api.post<API.EvalComparison>(
        `/api/agents/${agentName}/eval/compare`,
        body,
      ),
  });
}

/** GET /api/agents/:name/eval/compare/:cid — 取缓存的对比结果。 */
export function useEvalComparison(
  agentName: string | undefined,
  cid: string | undefined,
) {
  return useQuery<API.EvalComparison>({
    queryKey: evalCompareKey(cid ?? ''),
    queryFn: () =>
      api.get<API.EvalComparison>(
        `/api/agents/${agentName}/eval/compare/${cid}`,
      ),
    enabled: !!agentName && !!cid,
    retry: false, // comparison_not_found 不重试（过期需重新对比）
  });
}

export { evalCompareKey as evalCompareQueryKey };
