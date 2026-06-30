import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';

/**
 * Agent 服务端态 hooks。
 *
 * 后端契约：internal/agent/handler
 * - GET    /api/teams/:tid/agents          → AgentListResponse（list）
 * - POST   /api/teams/:tid/agents          → Agent（create，status=draft）
 * - GET    /api/agents/:name               → Agent（detail，含 current_user_role）
 * - PATCH  /api/agents/:name               → Agent（update）
 * - POST   /api/agents/:name/publish       → Agent（首次发布含 secret_key + default_bearer_token）
 * - POST   /api/agents/:name/disable       → Agent
 * - POST   /api/agents/:name/archive       → Agent
 * - POST   /api/agents/:name/restore       → Agent
 * - POST   /api/agents/:name/duplicate     → Agent
 * - DELETE /api/agents/:name               → 204（软删）
 *
 * 写操作 onSuccess 失效 agent 详情 + Team agents 列表缓存。
 * spec: queryKey=['agent', name] 不含 tab，staleTime 60s（多 Tab 切换不重复 fetch）。
 */

const teamAgentsKey = (tid: string) => ['team', tid, 'agents'] as const;
const agentKey = (name: string) => ['agent', name] as const;
const runsKey = (name: string) => ['runs', name] as const;

/** GET /api/teams/:tid/agents — Team 下的 Agent 列表 */
export function useTeamAgents(tid: string | undefined) {
  return useQuery<API.Agent[]>({
    queryKey: teamAgentsKey(tid ?? ''),
    queryFn: async () => {
      const res = await api.get<API.AgentListResponse>(
        `/api/teams/${tid}/agents`,
      );
      return res.items;
    },
    enabled: !!tid,
  });
}

/** GET /api/agents/:name — Agent 详情（含 current_user_role） */
export function useAgent(name: string | undefined) {
  return useQuery<API.Agent>({
    queryKey: agentKey(name ?? ''),
    queryFn: () => api.get<API.Agent>(`/api/agents/${name}`),
    enabled: !!name,
    staleTime: 60_000,
  });
}

/** POST /api/teams/:tid/agents — 创建 Agent（status=draft） */
export function useCreateAgent(tid: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, API.CreateAgentRequest>({
    mutationFn: (body) => api.post<API.Agent>(`/api/teams/${tid}/agents`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: teamAgentsKey(tid) });
    },
  });
}

/** PATCH /api/agents/:name — 更新 Agent 配置 */
export function useUpdateAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, API.UpdateAgentRequest>({
    mutationFn: (body) => api.patch<API.Agent>(`/api/agents/${name}`, body),
    onSuccess: (data) => {
      qc.setQueryData(agentKey(name), data);
      // 改 status 可能影响日志，invalidate runs
      qc.invalidateQueries({ queryKey: runsKey(name) });
    },
  });
}

/** POST /api/agents/:name/publish — 发布（首次返回 SK + default Bearer） */
export function usePublishAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, void>({
    mutationFn: () => api.post<API.Agent>(`/api/agents/${name}/publish`),
    onSuccess: (data) => {
      qc.setQueryData(agentKey(name), data);
      qc.invalidateQueries({ queryKey: runsKey(name) });
    },
  });
}

/** POST /api/agents/:name/disable — 停用 */
export function useDisableAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, void>({
    mutationFn: () => api.post<API.Agent>(`/api/agents/${name}/disable`),
    onSuccess: (data) => {
      qc.setQueryData(agentKey(name), data);
      qc.invalidateQueries({ queryKey: runsKey(name) });
    },
  });
}

/** POST /api/agents/:name/archive — 归档 */
export function useArchiveAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, void>({
    mutationFn: () => api.post<API.Agent>(`/api/agents/${name}/archive`),
    onSuccess: (data) => {
      qc.setQueryData(agentKey(name), data);
    },
  });
}

/** POST /api/agents/:name/restore — 恢复 */
export function useRestoreAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, void>({
    mutationFn: () => api.post<API.Agent>(`/api/agents/${name}/restore`),
    onSuccess: (data) => {
      qc.setQueryData(agentKey(name), data);
    },
  });
}

/** POST /api/agents/:name/duplicate — 复制 */
export function useDuplicateAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<API.Agent, Error, API.DuplicateAgentRequest>({
    mutationFn: (body) =>
      api.post<API.Agent>(`/api/agents/${name}/duplicate`, body),
    onSuccess: () => {
      // 复制产生新 Agent，Team 列表需刷新；新 Agent 所属 team 由后端决定
      qc.invalidateQueries({ queryKey: ['team'] });
    },
  });
}

/** DELETE /api/agents/:name — 软删 */
export function useDeleteAgent(name: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, void>({
    mutationFn: () => api.delete<void>(`/api/agents/${name}`),
    onSuccess: () => {
      qc.removeQueries({ queryKey: agentKey(name) });
      qc.invalidateQueries({ queryKey: ['team'] });
    },
  });
}

// --- Agent 绑定 skill / mcp（配置 Tab 用）---
// PUT /api/teams/:tid/agents/:name/skills    body: []string（skill_id 全量替换）
// PUT /api/teams/:tid/agents/:name/mcp-servers body: [{mcp_server_id, override_config?}]
// 校验：每个项须 status=published AND enabled，否则 400 skill_not_found/mcp_not_found。

/** PUT /api/teams/:tid/agents/:name/skills — 绑定 skills（全量替换 skill_id 数组） */
export function usePutAgentSkills(tid: string, name: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, API.PutAgentSkillsRequest>({
    mutationFn: (body) => api.put<void>(`/api/teams/${tid}/agents/${name}/skills`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: agentKey(name) });
    },
  });
}

/** PUT /api/teams/:tid/agents/:name/mcp-servers — 绑定 mcp-servers（全量替换，含 override_config） */
export function usePutAgentMCPServers(tid: string, name: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, API.PutAgentMCPServersRequest>({
    mutationFn: (body) =>
      api.put<void>(`/api/teams/${tid}/agents/${name}/mcp-servers`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: agentKey(name) });
    },
  });
}

export { teamAgentsKey, agentKey, runsKey };
