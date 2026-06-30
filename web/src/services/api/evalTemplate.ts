import { useMutation, useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * 评估模板服务端态 hooks。
 *
 * 后端契约：internal/eval/handler/templates.go
 * - GET  /api/eval/templates            → { items: Template[] }（?category=）
 * - POST /api/eval/templates             → Template (201)
 * - POST /api/eval/templates/:tid/use    → Scenario (201)（body { name }）
 *
 * 鉴权：list/create 在 JWT 组；use 在 RequireAgentRole(write)。
 *
 * 注：useTemplate 后端 resolveAgentID 依赖 URL :name，但路由挂 /api/eval/templates
 * 下（无 :name）——这是后端路由归属问题，非本前端 change 范围。前端按 spec 调用，
 * body 传新场景 name；目标 agent 由页面上下文决定（POST /scenarios 兜底路径见
 * ScenarioEditor 的「从模板创建」）。
 */

const evalTemplatesKey = (category?: string) =>
  ['eval', 'templates', category ?? 'all'] as const;

/** GET /api/eval/templates — 模板列表 */
export function useEvalTemplates(category?: string) {
  return useQuery<API.EvalTemplate[]>({
    queryKey: evalTemplatesKey(category),
    queryFn: async () => {
      const res = await api.get<API.EvalTemplateListResponse>(
        '/api/eval/templates',
        category ? { category } : undefined,
      );
      return res.items;
    },
  });
}

/** POST /api/eval/templates/:tid/use — 用模板创建场景 */
export function useEvalTemplateUse() {
  return useMutation<API.EvalScenario, Error, { tid: string; name?: string }>({
    mutationFn: ({ tid, name }) =>
      api.post<API.EvalScenario>(`/api/eval/templates/${tid}/use`, { name }),
  });
}

export { evalTemplatesKey as evalTemplatesQueryKey };
