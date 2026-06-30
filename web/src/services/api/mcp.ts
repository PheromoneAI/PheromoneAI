import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { request } from '@umijs/max';
import { api } from './client';

/**
 * MCP server 注册表 hooks（Hub 页 + CapabilitiesSelector 数据源）。
 *
 * 后端契约：internal/plugin/handler
 * - GET    /api/mcp-servers             → CapabilityListResponse<MCPServer>
 *   · 默认：published AND enabled
 *   · ?scope=mine：本人全状态
 * - GET    /api/mcp-servers/:id         → MCPServer（脱敏 headers）
 * - POST   /api/mcp-servers             → {mcp_server_id}（JSON）
 * - PUT    /api/mcp-servers/:id         → MCPServer（JSON，admin 或 pending 创建者）
 * - DELETE /api/mcp-servers/:id         → 204（admin 或 pending 创建者；?force=true）
 * - GET    /api/admin/mcp-servers/:id/full → MCPServerFull（解密 headers，admin）
 */

const MCP_KEY = ['mcp-servers'] as const;
const mcpMineKey = ['mcp-servers', 'mine'] as const;

/** GET /api/mcp-servers — MCP 列表（CapabilitiesSelector / Hub 已发布用） */
export function useMCPList(params?: { scope?: 'mine' }) {
  return useQuery<API.MCPServer[]>({
    queryKey: params?.scope === 'mine' ? mcpMineKey : MCP_KEY,
    queryFn: async () => {
      const res = await api.get<API.CapabilityListResponse<API.MCPServer>>('/api/mcp-servers', {
        scope: params?.scope,
      });
      return res.items;
    },
  });
}

/** GET /api/mcp-servers/:id — MCP 详情（脱敏 headers） */
export function useMCPDetail(id: string | undefined) {
  return useQuery<API.MCPServer>({
    queryKey: ['mcp-server', id ?? ''],
    queryFn: () => api.get<API.MCPServer>(`/api/mcp-servers/${id}`),
    enabled: !!id,
  });
}

/** POST /api/mcp-servers — 创建 MCP（JSON） */
export function useCreateMCP() {
  const qc = useQueryClient();
  return useMutation<API.CreateMCPServerResponse, Error, API.CreateMCPServerRequest>({
    mutationFn: (body) => api.post<API.CreateMCPServerResponse>('/api/mcp-servers', body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: mcpMineKey });
      qc.invalidateQueries({ queryKey: MCP_KEY });
    },
  });
}

/** PUT /api/mcp-servers/:id — 更新 MCP（JSON，admin 或 pending 创建者）。
 *  id 作为 mutation 参数传入。 */
export function useUpdateMCP() {
  const qc = useQueryClient();
  return useMutation<API.MCPServer, Error, { id: string; body: API.CreateMCPServerRequest }>({
    mutationFn: ({ id, body }) => api.put<API.MCPServer>(`/api/mcp-servers/${id}`, body),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: mcpMineKey });
      qc.invalidateQueries({ queryKey: MCP_KEY });
    },
  });
}

/** DELETE /api/mcp-servers/:id — 删除 MCP（admin 或 pending 创建者；force 清引用）。
 *  id 作为 mutation 参数传入。 */
export function useDeleteMCP() {
  const qc = useQueryClient();
  return useMutation<void, Error, { id: string; force?: boolean }>({
    mutationFn: ({ id, force }) =>
      request<void>(`/api/mcp-servers/${id}`, {
        method: 'DELETE',
        params: force ? { force: 'true' } : undefined,
      }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: mcpMineKey });
      qc.invalidateQueries({ queryKey: MCP_KEY });
    },
  });
}

export { MCP_KEY, mcpMineKey };
