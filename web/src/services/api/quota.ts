import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';

/**
 * Agent 配额 hooks（SettingsTab 用）。
 *
 * 后端契约：internal/ratelimit/handler（add-rate-limit-quota）
 * - GET    /api/agents/:name/quota         → QuotaConfig（无配置返回 DefaultQuotaConfig）
 * - PUT    /api/agents/:name/quota         → QuotaConfig
 * - DELETE /api/agents/:name/quota         → 204（恢复默认）
 * - GET    /api/agents/:name/quota/usage   → QuotaUsage（top callers）
 * - GET    /api/agents/:name/quota/history → QuotaHistory（按日聚合，排除 sandbox/eval）
 */

const quotaKey = (name: string) => ['agent', name, 'quota'] as const;

/** GET /api/agents/:name/quota — 当前配额配置 */
export function useQuota(name: string | undefined) {
  return useQuery<API.QuotaConfig>({
    queryKey: quotaKey(name ?? ''),
    queryFn: () => api.get<API.QuotaConfig>(`/api/agents/${name}/quota`),
    enabled: !!name,
  });
}

/** PUT /api/agents/:name/quota — 更新配额 */
export function useUpdateQuota(name: string) {
  const qc = useQueryClient();
  return useMutation<API.QuotaConfig, Error, API.QuotaConfig>({
    mutationFn: (body) => api.put<API.QuotaConfig>(`/api/agents/${name}/quota`, body),
    onSuccess: (data) => {
      qc.setQueryData(quotaKey(name), data);
    },
  });
}

/** DELETE /api/agents/:name/quota — 恢复默认配额 */
export function useResetQuota(name: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, void>({
    mutationFn: () => api.delete<void>(`/api/agents/${name}/quota`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: quotaKey(name) });
    },
  });
}

/** GET /api/agents/:name/quota/usage — 使用统计（top callers） */
export function useQuotaUsage(name: string | undefined) {
  return useQuery<API.QuotaUsage>({
    queryKey: ['agent', name ?? '', 'quota', 'usage'],
    queryFn: () => api.get<API.QuotaUsage>(`/api/agents/${name}/quota/usage`),
    enabled: !!name,
  });
}

/** GET /api/agents/:name/quota/history — 历史聚合 */
export function useQuotaHistory(name: string | undefined) {
  return useQuery<API.QuotaHistory>({
    queryKey: ['agent', name ?? '', 'quota', 'history'],
    queryFn: () => api.get<API.QuotaHistory>(`/api/agents/${name}/quota/history`),
    enabled: !!name,
  });
}

export { quotaKey };
