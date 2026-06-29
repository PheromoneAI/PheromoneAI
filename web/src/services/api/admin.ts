import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';
import { TEAMS_KEY } from './team';

/**
 * 平台 Admin 跨 Team 视图 hooks。
 *
 * 后端契约：internal/team/handler/handler.go
 * - GET  /api/admin/teams               → TeamListResponse（含已删除，?include_deleted=true& q=&page=&page_size=）
 * - POST /api/admin/teams/:tid/owner    → Team（指派 Owner；RequirePlatformAdmin）
 */

/** GET /api/admin/teams — 跨 Team 列表（仅平台 Admin） */
export function useAdminTeams(params?: {
  q?: string;
  include_deleted?: boolean;
  page?: number;
  page_size?: number;
}) {
  return useQuery<API.TeamListResponse>({
    queryKey: ['admin', 'teams', params] as const,
    queryFn: () =>
      api.get<API.TeamListResponse>('/api/admin/teams', {
        q: params?.q,
        include_deleted: params?.include_deleted ? 'true' : undefined,
        page: params?.page,
        page_size: params?.page_size,
      }),
  });
}

/** POST /api/admin/teams/:tid/owner — 指派 Owner */
export function useAppointOwner() {
  const qc = useQueryClient();
  return useMutation<API.Team, Error, { tid: string; user_id: string }>({
    mutationFn: ({ tid, user_id }) =>
      api.post<API.Team>(`/api/admin/teams/${tid}/owner`, { user_id }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
      qc.invalidateQueries({ queryKey: ['admin', 'teams'] });
    },
  });
}
