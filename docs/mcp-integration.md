# MCP 集成指南

pheromoneai 通过 `mcp_servers` 注册表管理 Model Context Protocol (MCP) 服务器，Agent 经 `agent_mcp_servers` 关联表挂载。本文档说明三种 transport 的注册方式与敏感字段加密。

## 注册（仅平台 Admin）

`POST /api/mcp-servers`（JSON，需 `RequirePlatformAdmin`）：

### stdio

本地子进程型 MCP：

```json
{
  "name": "filesystem",
  "transport_type": "stdio",
  "command": "npx",
  "args": ["-y", "@modelcontextprotocol/server-filesystem", "/data"],
  "env": { "NODE_ENV": "production" }
}
```

校验：`transport_type=stdio` 时 `command` 必填非空；`args` 是数组。

### sse

HTTP SSE 型 MCP：

```json
{
  "name": "remote-tools",
  "transport_type": "sse",
  "server_url": "https://mcp.example.com/sse",
  "headers": {
    "Authorization": "Bearer my-token",
    "Content-Type": "application/json"
  }
}
```

校验：`transport_type=sse` 或 `streamable_http` 时 `server_url` 必填且为 `http(s)://` 合法 URL（否则 `mcp_invalid_url`）。

### streamable_http

与 sse 同校验，仅 transport 标记不同：

```json
{
  "name": "streamable",
  "transport_type": "streamable_http",
  "server_url": "https://mcp.example.com/mcp"
}
```

## 敏感 headers 加密

`mcp_servers.headers` 是 JSONB，存任意 HTTP header。其中敏感字段在写入时自动 AES-256-GCM 加密（复用 `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY`），存储形态：

```json
{
  "Authorization": { "_encrypted": true, "value": "<base64 cipher>" },
  "Content-Type": "application/json"
}
```

加密白名单（大小写不敏感）：`Authorization`、`X-API-Key`、`X-Auth-Token`、`Cookie`。白名单外字段明文存储（便于 DB 调试）。

- **写入**：handler 自动识别白名单字段并加密，调用方传明文即可。
- **读取**：worker `LoadCapabilities` 解密后传给 MCP client 明文 headers；admin `GET /api/mcp-servers` 响应中敏感字段返回 `<redacted>`，**永不**回显密文或明文。

## 关联到 Agent

`PUT /api/teams/{tid}/agents/{name}/mcp-servers`（需 `RequireAgentRole(admin,write)`）全量替换 Agent 的 MCP 关联：

```json
[
  { "mcp_server_id": "mcp-abc" },
  { "mcp_server_id": "mcp-xyz", "override_config": { "env": { "EXTRA": "1" } } }
]
```

- body 是完整数组（PUT 语义：全量替换）。
- `override_config` 可选，按 key 合并到 server 的 `env`/`headers` 基底，同名 key override 优先。
- 写完后 admin `PUBLISH agent:{id}:invalidate`，worker 订阅后清缓存重新加载。

## 删除

`DELETE /api/mcp-servers/{id}`：有 Agent 引用时返回 409 `resource_in_use`（body 含引用 Agent 列表，≤20 条）；平台 Admin `?force=true` 强制删（先清 `agent_mcp_servers` 关联 + 审计日志 `mcp_server_force_deleted`）。
EOF
