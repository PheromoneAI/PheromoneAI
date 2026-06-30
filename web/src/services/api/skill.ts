import { useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * Skill 注册表 hooks（CapabilitiesSelector 数据源）。
 *
 * 后端契约：internal/plugin/handler listSkills
 * - GET /api/skills?include_disabled=true → {items: Skill[], total}
 *
 * v0.1 选择器只列 enabled skill（非 platform admin 不传 include_disabled）。
 */

/** GET /api/skills — Skill 列表（CapabilitiesSelector 用） */
export function useSkillList() {
  return useQuery<API.Skill[]>({
    queryKey: ['skills'],
    queryFn: async () => {
      const res = await api.get<API.CapabilityListResponse<API.Skill>>(
        '/api/skills',
      );
      return res.items;
    },
  });
}
