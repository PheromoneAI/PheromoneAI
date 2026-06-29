import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from './client';

/**
 * Team 模型服务端态 hooks。
 *
 * 后端契约：internal/model/handler/handler.go
 * - GET    /api/teams/:tid/models      → TeamModelListResponse
 * - POST   /api/teams/:tid/models      → TeamModel（201；owner/admin）
 * - PATCH  /api/teams/:tid/models/:id  → TeamModel（owner/admin；api_key 留空不改）
 * - DELETE /api/teams/:tid/models/:id  → 204（被 Agent 引用时 409 model_in_use）
 */

const modelsKey = (tid: string) => ['team', tid, 'models'] as const;

/** GET /api/teams/:tid/models */
export function useTeamModels(tid: string | undefined) {
  return useQuery<API.TeamModel[]>({
    queryKey: modelsKey(tid ?? ''),
    queryFn: async () => {
      const res = await api.get<API.TeamModelListResponse>(
        `/api/teams/${tid}/models`,
      );
      return res.items;
    },
    enabled: !!tid,
  });
}

/** POST /api/teams/:tid/models — 创建模型（api_key 加密存储，仅创建时输入一次） */
export function useCreateModel(tid: string) {
  const qc = useQueryClient();
  return useMutation<API.TeamModel, Error, API.CreateModelRequest>({
    mutationFn: (body) =>
      api.post<API.TeamModel>(`/api/teams/${tid}/models`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: modelsKey(tid) });
    },
  });
}

/** PATCH /api/teams/:tid/models/:id — 更新模型（api_key 留空不修改） */
export function useUpdateModel(tid: string) {
  const qc = useQueryClient();
  return useMutation<
    API.TeamModel,
    Error,
    { id: string; body: API.UpdateModelRequest }
  >({
    mutationFn: ({ id, body }) =>
      api.patch<API.TeamModel>(`/api/teams/${tid}/models/${id}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: modelsKey(tid) });
    },
  });
}

/** DELETE /api/teams/:tid/models/:id — 删除模型（被引用时 409 model_in_use） */
export function useDeleteModel(tid: string) {
  const qc = useQueryClient();
  return useMutation<void, Error, string>({
    mutationFn: (id) => api.delete<void>(`/api/teams/${tid}/models/${id}`),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: modelsKey(tid) });
    },
  });
}

export { modelsKey };
