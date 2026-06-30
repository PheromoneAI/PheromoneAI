import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';

/**
 * Agent 凭证服务端态 hooks。
 *
 * 后端契约：internal/agent/credentials/handler
 * - GET    /api/agents/:name/tokens              → TokenListResponse（Bearer 列表 + AK 摘要）
 * - POST   /api/agents/:name/tokens              → CreateTokenResponse（一次性明文 token）
 * - DELETE /api/agents/:name/tokens/:id          → 204（吊销）
 * - GET    /api/agents/:name/access-key          → AccessKeySummary（无 SK）
 * - POST   /api/agents/:name/access-key/reveal   → RevealSecretKeyResponse（需 verification_token）
 * - POST   /api/agents/:name/access-key/reset    → RevealSecretKeyResponse（需 verification_token）
 * - POST   /api/auth/verification-token          → VerificationTokenResponse（二次验证短 token）
 *
 * reveal/reset SK 需先调 verification-token（后端校验 JWT 5min 新鲜度）。
 */

const credentialsKey = (name: string) => ['agent', name, 'credentials'] as const;

/** GET /api/agents/:name/tokens — Bearer Token 列表 + AK 摘要 */
export function useTokenList(name: string | undefined) {
  return useQuery<API.TokenListResponse>({
    queryKey: credentialsKey(name ?? ''),
    queryFn: () => api.get<API.TokenListResponse>(`/api/agents/${name}/tokens`),
    enabled: !!name,
  });
}

/** POST /api/agents/:name/tokens — 创建 Bearer Token（一次性返回明文） */
export function useCreateToken(name: string) {
  const qc = useQueryClient();
  return useMutation<API.CreateTokenResponse, Error, API.CreateTokenRequest>({
    mutationFn: (body) =>
      api.post<API.CreateTokenResponse>(`/api/agents/${name}/tokens`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: credentialsKey(name) });
    },
  });
}

/** DELETE /api/agents/:name/tokens/:id — 吊销 Bearer Token */
export function useRevokeToken(name: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.delete<void>(`/api/agents/${name}/tokens/${id}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: credentialsKey(name) });
    },
  });
}

/** GET /api/agents/:name/access-key — AK 摘要（无 SK） */
export function useAccessKey(name: string | undefined) {
  return useQuery<API.AccessKeySummary>({
    queryKey: ['agent', name ?? '', 'access-key'],
    queryFn: () => api.get<API.AccessKeySummary>(`/api/agents/${name}/access-key`),
    enabled: !!name,
  });
}

/** POST /api/auth/verification-token — 获取二次验证短 token（reveal/reset SK 前置） */
export function useVerificationToken() {
  return useMutation<API.VerificationTokenResponse, Error, void>({
    mutationFn: () =>
      api.post<API.VerificationTokenResponse>('/api/auth/verification-token'),
  });
}

/** POST /api/agents/:name/access-key/reveal — 查看 SK（需 verification_token） */
export function useRevealSecretKey(name: string) {
  return useMutation<API.RevealSecretKeyResponse, Error, { verification_token: string }>({
    mutationFn: (body) =>
      api.post<API.RevealSecretKeyResponse>(
        `/api/agents/${name}/access-key/reveal`,
        body,
      ),
  });
}

/** POST /api/agents/:name/access-key/reset — 重置 AK/SK（需 verification_token） */
export function useResetAKSK(name: string) {
  const qc = useQueryClient();
  return useMutation<API.RevealSecretKeyResponse, Error, { verification_token: string }>({
    mutationFn: (body) =>
      api.post<API.RevealSecretKeyResponse>(
        `/api/agents/${name}/access-key/reset`,
        body,
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: credentialsKey(name) });
      qc.invalidateQueries({ queryKey: ['agent', name, 'access-key'] });
    },
  });
}

export { credentialsKey };
