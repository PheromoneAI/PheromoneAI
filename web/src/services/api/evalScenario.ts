import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';

/**
 * 评估场景服务端态 hooks。
 *
 * 后端契约：internal/eval/handler/scenarios.go
 * - GET    /api/agents/:name/eval/scenarios           → { items: Scenario[] }
 * - POST   /api/agents/:name/eval/scenarios           → Scenario (201)
 * - GET    /api/agents/:name/eval/scenarios/:sid      → Scenario
 * - PUT    /api/agents/:name/eval/scenarios/:sid      → Scenario
 * - DELETE /api/agents/:name/eval/scenarios/:sid      → 204
 * - POST   /api/agents/:name/eval/scenarios/:sid/duplicate → Scenario (201)
 * - POST   /api/agents/:name/eval/scenarios/:sid/runs     → { eval_run_id }
 *
 * 鉴权：RequireAgentRole(read 创建/删除/复制 write、运行 write)。
 */

const evalScenariosKey = (agentName: string) =>
  ['eval', 'scenarios', agentName] as const;
const evalScenarioKey = (agentName: string, sid: string) =>
  ['eval', 'scenario', agentName, sid] as const;

/** GET /api/agents/:name/eval/scenarios — 场景列表 */
export function useEvalScenarios(agentName: string | undefined) {
  return useQuery<API.EvalScenario[]>({
    queryKey: evalScenariosKey(agentName ?? ''),
    queryFn: async () => {
      const res = await api.get<API.EvalScenarioListResponse>(
        `/api/agents/${agentName}/eval/scenarios`,
      );
      return res.items;
    },
    enabled: !!agentName,
  });
}

/** GET /api/agents/:name/eval/scenarios/:sid — 场景详情 */
export function useEvalScenario(
  agentName: string | undefined,
  sid: string | undefined,
) {
  return useQuery<API.EvalScenario>({
    queryKey: evalScenarioKey(agentName ?? '', sid ?? ''),
    queryFn: () =>
      api.get<API.EvalScenario>(
        `/api/agents/${agentName}/eval/scenarios/${sid}`,
      ),
    enabled: !!agentName && !!sid,
  });
}

/** POST /api/agents/:name/eval/scenarios — 创建场景 */
export function useCreateEvalScenario(agentName: string) {
  const qc = useQueryClient();
  return useMutation<API.EvalScenario, Error, API.EvalScenarioRequest>({
    mutationFn: (body) =>
      api.post<API.EvalScenario>(
        `/api/agents/${agentName}/eval/scenarios`,
        body,
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: evalScenariosKey(agentName) });
    },
  });
}

/** PUT /api/agents/:name/eval/scenarios/:sid — 更新场景 */
export function useUpdateEvalScenario(
  agentName: string,
  sid: string | undefined,
) {
  const qc = useQueryClient();
  return useMutation<API.EvalScenario, Error, API.EvalScenarioRequest>({
    mutationFn: (body) =>
      api.put<API.EvalScenario>(
        `/api/agents/${agentName}/eval/scenarios/${sid}`,
        body,
      ),
    onSuccess: (data) => {
      qc.invalidateQueries({ queryKey: evalScenariosKey(agentName) });
      if (sid) qc.setQueryData(evalScenarioKey(agentName, sid), data);
    },
  });
}

/** DELETE /api/agents/:name/eval/scenarios/:sid — 删除场景 */
export function useDeleteEvalScenario(agentName: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (sid) =>
      api.delete<void>(`/api/agents/${agentName}/eval/scenarios/${sid}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: evalScenariosKey(agentName) });
    },
  });
}

/** POST /api/agents/:name/eval/scenarios/:sid/duplicate — 复制场景 */
export function useDuplicateEvalScenario(agentName: string) {
  const qc = useQueryClient();
  return useMutation<API.EvalScenario, Error, string>({
    mutationFn: (sid) =>
      api.post<API.EvalScenario>(
        `/api/agents/${agentName}/eval/scenarios/${sid}/duplicate`,
      ),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: evalScenariosKey(agentName) });
    },
  });
}

/** POST /api/agents/:name/eval/scenarios/:sid/runs — 启动评估运行 */
export function useStartEvalRun(agentName: string) {
  return useMutation<API.EvalRunStartResponse, Error, string>({
    mutationFn: (sid) =>
      api.post<API.EvalRunStartResponse>(
        `/api/agents/${agentName}/eval/scenarios/${sid}/runs`,
      ),
  });
}

export {
  evalScenariosKey as evalScenariosQueryKey,
  evalScenarioKey as evalScenarioQueryKey,
};
