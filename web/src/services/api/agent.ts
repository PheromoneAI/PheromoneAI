import { useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * Team 下 Agent 列表 hook（TeamDetail 的 Agent Tab 用）。
 *
 * 后端契约：internal/agent/handler/crud.go listAgents
 * - GET /api/teams/:tid/agents → AgentListResponse
 *   支持 ?status=&q=&page=&page_size= 过滤
 *
 * 完整 Agent 详情/CRUD hooks 由 add-web-agent-detail-tabs 接入。
 */

const teamAgentsKey = (tid: string) => ['team', tid, 'agents'] as const;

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

export { teamAgentsKey };
