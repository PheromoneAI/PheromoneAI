import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { request } from '@umijs/max';
import { api } from './client';
import { TEAMS_KEY } from './team';
import { SKILLS_KEY, skillsMineKey } from './skill';
import { MCP_KEY, mcpMineKey } from './mcp';

/**
 * 平台 Admin hooks。
 *
 * 后端契约：
 * - GET  /api/admin/teams               → TeamListResponse（含已删除）
 * - POST /api/admin/teams/:tid/owner    → Team（指派 Owner）
 * - GET  /api/admin/users               → AdminUserListResponse（?include_deleted）
 * - PATCH /api/admin/users/:uid         → AdminUser（授/撤 admin，body: is_platform_admin）
 * - POST  /api/admin/users/:uid/ban     → AdminUser（body: reason 可选）
 * - DELETE /api/admin/users/:uid        → AdminUser（软删）
 * - GET    /api/admin/skills            → CapabilityListResponse<Skill>（全部状态）
 * - POST   /api/admin/skills/:sid/review → Skill（body: action approve/reject, reason）
 * - PATCH  /api/admin/skills/:sid/visibility → Skill（body: enabled）
 * - DELETE /api/admin/skills/:sid       → 204（强制删除）
 * - GET    /api/admin/mcp-servers       → CapabilityListResponse<MCPServer>
 * - GET    /api/admin/mcp-servers/:id/full → MCPServerFull（解密 headers）
 * - POST   /api/admin/mcp-servers/:id/review → MCPServer
 * - PATCH  /api/admin/mcp-servers/:id/visibility → MCPServer
 * - DELETE /api/admin/mcp-servers/:id   → 204
 *
 * 所有 /api/admin/* 由后端 RequirePlatformAdmin 守卫。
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

// --- 用户管理 ---

/** GET /api/admin/users — 用户列表 */
export function useAdminUsers(params?: { include_deleted?: boolean }) {
  return useQuery<API.AdminUserListResponse>({
    queryKey: ['admin', 'users', params] as const,
    queryFn: () =>
      api.get<API.AdminUserListResponse>('/api/admin/users', {
        include_deleted: params?.include_deleted ? 'true' : undefined,
      }),
  });
}

/** PATCH /api/admin/users/:uid — 授予/撤销 platform admin */
export function usePatchUserAdmin() {
  const qc = useQueryClient();
  return useMutation<API.AdminUser, Error, { uid: string; is_platform_admin: boolean }>({
    mutationFn: ({ uid, is_platform_admin }) =>
      api.patch<API.AdminUser>(`/api/admin/users/${uid}`, { is_platform_admin }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'users'] });
    },
  });
}

/** POST /api/admin/users/:uid/ban — 封禁（reason 可选） */
export function useBanUser() {
  const qc = useQueryClient();
  return useMutation<API.AdminUser, Error, { uid: string; reason?: string }>({
    mutationFn: ({ uid, reason }) =>
      api.post<API.AdminUser>(`/api/admin/users/${uid}/ban`, reason ? { reason } : {}),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'users'] });
    },
  });
}

/** DELETE /api/admin/users/:uid — 软删用户 */
export function useDeleteUser() {
  const qc = useQueryClient();
  return useMutation<API.AdminUser, Error, { uid: string }>({
    mutationFn: ({ uid }) => api.delete<API.AdminUser>(`/api/admin/users/${uid}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'users'] });
    },
  });
}

// --- Skill 审核 ---

/** GET /api/admin/skills — 全部 Skill（含 pending/rejected） */
export function useAdminSkills() {
  return useQuery<API.Skill[]>({
    queryKey: ['admin', 'skills'] as const,
    queryFn: async () => {
      const res = await api.get<API.CapabilityListResponse<API.Skill>>('/api/admin/skills');
      return res.items;
    },
  });
}

/** POST /api/admin/skills/:sid/review — 审核（approve/reject） */
export function useReviewSkill() {
  const qc = useQueryClient();
  return useMutation<API.Skill, Error, { sid: string; body: API.ReviewRequest }>({
    mutationFn: ({ sid, body }) =>
      api.post<API.Skill>(`/api/admin/skills/${sid}/review`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'skills'] });
      qc.invalidateQueries({ queryKey: skillsMineKey });
      qc.invalidateQueries({ queryKey: SKILLS_KEY });
    },
  });
}

/** PATCH /api/admin/skills/:sid/visibility — 上架/下架 */
export function useSetSkillVisibility() {
  const qc = useQueryClient();
  return useMutation<API.Skill, Error, { sid: string; enabled: boolean }>({
    mutationFn: ({ sid, enabled }) =>
      api.patch<API.Skill>(`/api/admin/skills/${sid}/visibility`, { enabled }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'skills'] });
      qc.invalidateQueries({ queryKey: skillsMineKey });
      qc.invalidateQueries({ queryKey: SKILLS_KEY });
    },
  });
}

/** DELETE /api/admin/skills/:sid — 强制删除 */
export function useAdminDeleteSkill() {
  const qc = useQueryClient();
  return useMutation<void, Error, { sid: string }>({
    mutationFn: ({ sid }) => request<void>(`/api/admin/skills/${sid}`, { method: 'DELETE' }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'skills'] });
      qc.invalidateQueries({ queryKey: skillsMineKey });
      qc.invalidateQueries({ queryKey: SKILLS_KEY });
    },
  });
}

// --- MCP 审核 ---

/** GET /api/admin/mcp-servers — 全部 MCP（含 pending/rejected） */
export function useAdminMCPs() {
  return useQuery<API.MCPServer[]>({
    queryKey: ['admin', 'mcp-servers'] as const,
    queryFn: async () => {
      const res = await api.get<API.CapabilityListResponse<API.MCPServer>>(
        '/api/admin/mcp-servers',
      );
      return res.items;
    },
  });
}

/** GET /api/admin/mcp-servers/:id/full — 解密完整配置（含 headers_full） */
export function useAdminMCPFull(id: string | undefined) {
  return useQuery<API.MCPServerFull>({
    queryKey: ['admin', 'mcp-servers', id ?? '', 'full'] as const,
    queryFn: () => api.get<API.MCPServerFull>(`/api/admin/mcp-servers/${id}/full`),
    enabled: !!id,
  });
}

/** POST /api/admin/mcp-servers/:id/review — 审核 */
export function useReviewMCP() {
  const qc = useQueryClient();
  return useMutation<API.MCPServer, Error, { id: string; body: API.ReviewRequest }>({
    mutationFn: ({ id, body }) =>
      api.post<API.MCPServer>(`/api/admin/mcp-servers/${id}/review`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'mcp-servers'] });
      qc.invalidateQueries({ queryKey: mcpMineKey });
      qc.invalidateQueries({ queryKey: MCP_KEY });
    },
  });
}

/** PATCH /api/admin/mcp-servers/:id/visibility — 上架/下架 */
export function useSetMCPVisibility() {
  const qc = useQueryClient();
  return useMutation<API.MCPServer, Error, { id: string; enabled: boolean }>({
    mutationFn: ({ id, enabled }) =>
      api.patch<API.MCPServer>(`/api/admin/mcp-servers/${id}/visibility`, { enabled }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'mcp-servers'] });
      qc.invalidateQueries({ queryKey: mcpMineKey });
      qc.invalidateQueries({ queryKey: MCP_KEY });
    },
  });
}

/** DELETE /api/admin/mcp-servers/:id — 强制删除 */
export function useAdminDeleteMCP() {
  const qc = useQueryClient();
  return useMutation<void, Error, { id: string }>({
    mutationFn: ({ id }) =>
      request<void>(`/api/admin/mcp-servers/${id}`, { method: 'DELETE' }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['admin', 'mcp-servers'] });
      qc.invalidateQueries({ queryKey: mcpMineKey });
      qc.invalidateQueries({ queryKey: MCP_KEY });
    },
  });
}
