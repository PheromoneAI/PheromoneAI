import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { request } from '@umijs/max';
import { api } from './client';

/**
 * Skill 注册表 hooks（Hub 页 + CapabilitiesSelector 数据源）。
 *
 * 后端契约：internal/plugin/handler
 * - GET    /api/skills             → CapabilityListResponse<Skill>
 *   · 默认：published AND enabled（Hub 已发布视图 / 选择器）
 *   · ?scope=mine：本人全状态（pending/published/rejected）
 * - GET    /api/skills/:sid        → SkillDetail（含 content）
 * - POST   /api/skills             → {skill_id}（multipart：skill_md + name/description/version）
 * - PUT    /api/skills/:sid        → Skill（multipart，admin 或 pending 创建者）
 * - DELETE /api/skills/:sid        → 204（admin 或 pending 创建者；?force=true 仅 admin）
 */

const SKILLS_KEY = ['skills'] as const;
const skillsMineKey = ['skills', 'mine'] as const;

/** GET /api/skills — Skill 列表（CapabilitiesSelector / Hub 已发布用，默认 published+enabled） */
export function useSkillList(params?: { scope?: 'mine' }) {
  return useQuery<API.Skill[]>({
    queryKey: params?.scope === 'mine' ? skillsMineKey : SKILLS_KEY,
    queryFn: async () => {
      const res = await api.get<API.CapabilityListResponse<API.Skill>>('/api/skills', {
        scope: params?.scope,
      });
      return res.items;
    },
  });
}

/** GET /api/skills/:sid — Skill 详情（含 content） */
export function useSkillDetail(sid: string | undefined) {
  return useQuery<API.SkillDetail>({
    queryKey: ['skill', sid ?? ''],
    queryFn: () => api.get<API.SkillDetail>(`/api/skills/${sid}`),
    enabled: !!sid,
  });
}

/** POST /api/skills — 上传 Skill（multipart：skill_md 文件 + name/description/version） */
export function useCreateSkill() {
  const qc = useQueryClient();
  return useMutation<API.CreateSkillResponse, Error, {
    skill_md: File;
    name: string;
    description?: string;
    version?: string;
  }>({
    mutationFn: (body) => {
      const formData = new FormData();
      formData.append('skill_md', body.skill_md);
      formData.append('name', body.name);
      if (body.description) formData.append('description', body.description);
      if (body.version) formData.append('version', body.version);
      // requestType: 'form' → multipart/form-data，浏览器带 boundary
      return request<API.CreateSkillResponse>('/api/skills', {
        method: 'POST',
        data: formData,
        requestType: 'form',
      });
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: skillsMineKey });
      qc.invalidateQueries({ queryKey: SKILLS_KEY });
    },
  });
}

/** PUT /api/skills/:sid — 更新 Skill（multipart，admin 或 pending 创建者）。
 *  sid 作为 mutation 参数传入（不绑定 hook），便于列表页对多项操作。 */
export function useUpdateSkill() {
  const qc = useQueryClient();
  return useMutation<
    API.Skill,
    Error,
    { sid: string; skill_md?: File; description?: string; version?: string; enabled?: boolean }
  >({
    mutationFn: ({ sid, ...body }) => {
      const formData = new FormData();
      if (body.skill_md) formData.append('skill_md', body.skill_md);
      if (body.description) formData.append('description', body.description);
      if (body.version) formData.append('version', body.version);
      if (body.enabled !== undefined) {
        formData.append('enabled', body.enabled ? 'true' : 'false');
      }
      return request<API.Skill>(`/api/skills/${sid}`, {
        method: 'PUT',
        data: formData,
        requestType: 'form',
      });
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: skillsMineKey });
      qc.invalidateQueries({ queryKey: SKILLS_KEY });
    },
  });
}

/** DELETE /api/skills/:sid — 删除 Skill（admin 或 pending 创建者；force 仅 admin）。
 *  sid 作为 mutation 参数传入。 */
export function useDeleteSkill() {
  const qc = useQueryClient();
  return useMutation<void, Error, { sid: string; force?: boolean }>({
    mutationFn: ({ sid, force }) =>
      request<void>(`/api/skills/${sid}`, {
        method: 'DELETE',
        params: force ? { force: 'true' } : undefined,
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: skillsMineKey });
      qc.invalidateQueries({ queryKey: SKILLS_KEY });
    },
  });
}

export { SKILLS_KEY, skillsMineKey };
