import { useQuery } from '@tanstack/react-query';
import { api } from './client';

/**
 * MCP server 注册表 hooks（CapabilitiesSelector 数据源）。
 *
 * 后端契约：internal/plugin/handler listMCPServers
 * - GET /api/mcp-servers?include_disabled=true → {items: MCPServer[], total}
 */

/** GET /api/mcp-servers — MCP server 列表（CapabilitiesSelector 用） */
export function useMCPList() {
  return useQuery<API.MCPServer[]>({
    queryKey: ['mcp-servers'],
    queryFn: async () => {
      const res = await api.get<API.CapabilityListResponse<API.MCPServer>>(
        '/api/mcp-servers',
      );
      return res.items;
    },
  });
}
