import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';

/**
 * Team 服务端态 hooks。
 *
 * 后端契约：internal/team/handler/handler.go
 * - GET    /api/teams          → TeamListResponse（当前用户所属 Team）
 * - POST   /api/teams          → Team（201）
 * - GET    /api/teams/:tid     → Team（含调用者 role）
 * - PATCH  /api/teams/:tid     → Team（owner only）
 * - DELETE /api/teams/:tid     → 204（owner only；有 Agent 时 409 team_has_agents）
 *
 * 写操作 onSuccess 失效列表缓存。
 */

const TEAMS_KEY = ['teams'] as const;
const teamKey = (tid: string) => ['team', tid] as const;

/** GET /api/teams — 当前用户所属 Team 列表 */
export function useTeamList() {
  return useQuery<API.Team[]>({
    queryKey: TEAMS_KEY,
    queryFn: async () => {
      const res = await api.get<API.TeamListResponse>('/api/teams');
      return res.items;
    },
  });
}

/** GET /api/teams/:tid — Team 详情（含调用者 role） */
export function useTeamDetail(tid: string | undefined) {
  return useQuery<API.Team>({
    queryKey: teamKey(tid ?? ''),
    queryFn: () => api.get<API.Team>(`/api/teams/${tid}`),
    enabled: !!tid,
  });
}

/** POST /api/teams — 创建 Team（创建者即 owner） */
export function useCreateTeam() {
  const qc = useQueryClient();
  return useMutation<API.Team, Error, API.CreateTeamRequest>({
    mutationFn: (body) => api.post<API.Team>('/api/teams', body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
    },
  });
}

/** PATCH /api/teams/:tid — 更新 Team（owner only） */
export function useUpdateTeam(tid: string) {
  const qc = useQueryClient();
  return useMutation<API.Team, Error, API.UpdateTeamRequest>({
    mutationFn: (body) => api.patch<API.Team>(`/api/teams/${tid}`, body),
    onSuccess: (data) => {
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
      qc.setQueryData(teamKey(tid), data);
    },
  });
}

/** DELETE /api/teams/:tid — 删除 Team（owner only；有 Agent 时 409） */
export function useDeleteTeam(tid: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, void>({
    mutationFn: () => api.delete<void>(`/api/teams/${tid}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
      qc.removeQueries({ queryKey: teamKey(tid) });
    },
  });
}

/** GET /api/teams/:tid/usage — Team 用量聚合（add-team-usage-aggregation，member+ 可见） */
export function useTeamUsage(tid: string | undefined, days = 30) {
  return useQuery<API.TeamUsageResponse>({
    queryKey: ['team', tid ?? '', 'usage', days] as const,
    queryFn: () => api.get<API.TeamUsageResponse>(`/api/teams/${tid}/usage`, { days }),
    enabled: !!tid,
  });
}

export { TEAMS_KEY, teamKey };
