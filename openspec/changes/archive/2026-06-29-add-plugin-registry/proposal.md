# Change: 插件注册表（Skill / MCP / ToolGroup）

## Why

`plugin-system` spec 定义了 Skill 全局注册表、MCP Server 注册表、ToolGroup 编译期注册框架、Agent 能力关联表的语义。schema 已建好（`add-schema-agents`），现在需要把：

1. ToolGroup 编译期注册框架（含两组内置 Tool：`web`、`file`）
2. Skill / MCP CRUD handler
3. SKILL.md S3/MinIO 上传与读取（基于 storage_url）
4. Agent 能力关联 handler（`PUT /api/agents/{name}/skills`、`/mcp-servers`、`/tool-groups`）
5. `LoadCapabilities(ctx, agentID)` 加载函数（含 LRU 缓存）

一次性实现到位，是 Phase 5 Agent CRUD 与 Phase 6 Worker eino runner 的关键依赖。

## What Changes

- 新增 `internal/plugin/toolgroup.go`：ToolGroup 注册框架（`RegisterGroup` / `GetGroup` / `ListGroups`），重名 panic
- 新增 `internal/plugin/tools/web/`：`web_search` + `fetch_url` 两个 eino BaseTool 实现
- 新增 `internal/plugin/tools/file/`：`read_file` + `write_file` 两个 BaseTool（沙盒目录限制）
- 新增 Skill CRUD handler：`GET/POST/PUT/DELETE /api/skills`，上传 SKILL.md 到对象存储
- 新增 MCP Server CRUD handler：`GET/POST/PUT/DELETE /api/mcp-servers`
- 新增 Agent 能力关联 handler：
  - `PUT /api/agents/{name}/skills`（重写关联列表）
  - `PUT /api/agents/{name}/mcp-servers`
  - `PATCH /api/agents/{name}/tool-groups`（仅改 `agents.tool_groups` JSONB 字段）
- 新增 `LoadCapabilities(ctx, agentID) (*AgentCapabilities, error)` Worker 加载入口
- 新增对象存储抽象 `internal/storage/objectstore.go`（S3 / MinIO 双适配，本地开发用 MinIO）
- Skill 强制只接受纯 Markdown（YAML frontmatter + 正文），拒绝二进制 / 大文件（> 1MB）

## Impact

- 影响 spec：`plugin-system` ADDED Requirements（细化 CRUD handler、上传约束、LoadCapabilities 实现、缓存策略）
- 影响代码：
  - 新建 `internal/plugin/toolgroup.go`
  - 新建 `internal/plugin/tools/web/{search.go,fetch.go}`
  - 新建 `internal/plugin/tools/file/{read.go,write.go}`
  - 新建 `internal/plugin/skill_handler.go`、`mcp_handler.go`、`agent_capability_handler.go`
  - 新建 `internal/plugin/loader.go`（LoadCapabilities）
  - 新建 `internal/storage/objectstore.go`、`s3_minio.go`
  - 新建 `internal/store/pg/queries/skills.sql`、`mcp_servers.sql`、`agent_skills.sql`、`agent_mcp_servers.sql`
  - 修改 `cmd/worker/main.go` / `cmd/gateway/main.go`：初始化 ObjectStore + 注册内置 ToolGroup
  - 修改 `internal/gateway/server.go` 注册路由

## Dependencies

- `add-schema-agents`（提供 skills_registry / mcp_servers / agent_skills / agent_mcp_servers 表）
- `add-rbac-middleware`（提供 `RequireTeamRole` / `RequireAgentRole` / `RequirePlatformAdmin`）
- `add-crypto-and-jwt-utilities`（加密 `mcp_servers.headers` 认证字段）
- `bootstrap-config-and-logging`（对象存储 endpoint / access key 配置）
- `bootstrap-postgres-and-redis`（Redis Pub/Sub 用于缓存失效）

## Non-goals

- 不实现"自定义 Tool"运行时注册（v0.2+，需考虑沙盒）
- 不实现 Skill ZIP 多文件包（spec 已明确 v0.1 只支持单 SKILL.md 文件）
- 不实现 MCP Server 的"实时连通性测试"（前端可调 `/api/mcp-servers/{id}/ping`，v0.2）
- 不实现 Skill 版本升级流（v0.1 直接覆盖 `version` 字段）
- 不实现 Skill 内容的语法 / Schema 校验（仅校验 YAML frontmatter 含 name + description）
- 不实现 `mcp_servers.oauth_config` 流程（v0.1 仅存字段，Worker 调用 MCP 时若 OAuth 失败报错）
- 不实现 `tool_search_enabled` 工具按需搜索（v0.2）
