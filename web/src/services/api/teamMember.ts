import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';
import { TEAMS_KEY } from './team';

/**
 * Team 成员服务端态 hooks。
 *
 * 后端契约：internal/team/handler/handler.go
 * - GET   /api/teams/:tid/members        → MemberListResponse
 * - POST  /api/teams/:tid/members        → Member（201；owner/admin；role≠owner）
 * - PATCH /api/teams/:tid/members/:uid   → Member（owner only；last_owner 409）
 * - DELETE /api/teams/:tid/members/:uid  → 204（owner/admin；last_owner 409）
 */

const membersKey = (tid: string) => ['team', tid, 'members'] as const;

/** GET /api/teams/:tid/members */
export function useTeamMembers(tid: string | undefined) {
  return useQuery<API.Member[]>({
    queryKey: membersKey(tid ?? ''),
    queryFn: async () => {
      const res = await api.get<API.MemberListResponse>(
        `/api/teams/${tid}/members`,
      );
      return res.items;
    },
    enabled: !!tid,
  });
}

/** POST /api/teams/:tid/members */
export function useAddMember(tid: string) {
  const qc = useQueryClient();
  return useMutation<API.Member, Error, API.AddMemberRequest>({
    mutationFn: (body) =>
      api.post<API.Member>(`/api/teams/${tid}/members`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: membersKey(tid) });
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
    },
  });
}

/** PATCH /api/teams/:tid/members/:uid — 改角色（owner only） */
export function useUpdateMemberRole(tid: string) {
  const qc = useQueryClient();
  return useMutation<API.Member, Error, { uid: string; role: API.TeamRole }>({
    mutationFn: ({ uid, role }) =>
      api.patch<API.Member>(`/api/teams/${tid}/members/${uid}`, { role }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: membersKey(tid) });
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
    },
  });
}

/** DELETE /api/teams/:tid/members/:uid — 移除成员 */
export function useRemoveMember(tid: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (uid) => api.delete<void>(`/api/teams/${tid}/members/${uid}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: membersKey(tid) });
      qc.invalidateQueries({ queryKey: TEAMS_KEY });
    },
  });
}

export { membersKey };
