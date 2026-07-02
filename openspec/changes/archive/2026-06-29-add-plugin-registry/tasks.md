# Tasks

## 1. ToolGroup 注册框架

- [x] 1.1 `internal/plugin/toolgroup.go`：
```go
type ToolGroup struct {
    Name        string
    Description string
    Tools       []tool.BaseTool
}

var groups = map[string]ToolGroup{}
var groupsMu sync.RWMutex

func RegisterGroup(name string, group ToolGroup)
func GetGroup(name string) (ToolGroup, bool)
func ListGroups() []ToolGroup
```
- [x] 1.2 重名 panic：`panic("duplicate tool group: " + name)`
- [x] 1.3 `RegisterAllBuiltinGroups()` 在 main 显式调用

## 2. 内置 Web Tool Group

- [x] 2.1 `internal/plugin/tools/web/search.go`：
  - `web_search(query, max_results=5)` → `[]SearchResult`
  - 后端用 SerpAPI / Bing / Google CSE（配置在 `config.yaml`，可选；缺失则 tool 返回空 + warn 日志）
  - 实现 eino `tool.InvokableTool` 接口
- [x] 2.2 `internal/plugin/tools/web/fetch.go`：
  - `fetch_url(url, max_length=8192)` → `{title, text, html?}`
  - 用 `net/http` + readability 库（go-readability）做正文抽取
  - 黑名单：内网 IP、localhost、metadata 服务（避免 SSRF）
- [x] 2.3 `package web` 提供 `Group()` 函数构造 `ToolGroup{Name:"web", Tools: [search, fetch]}`

## 3. 内置 File Tool Group

- [x] 3.1 `internal/plugin/tools/file/read.go`：
  - `read_file(path)` → 文件内容（最大 1MB）
  - 沙盒目录：仅允许 Worker 配置的 `sandbox_root`（默认 `/var/lib/pheromoneai/sandbox/{run_id}`）
  - 路径校验：`filepath.Clean` + 拒绝绝对路径 / `../`
- [x] 3.2 `internal/plugin/tools/file/write.go`：
  - `write_file(path, content)` → ok
  - 同沙盒约束
- [x] 3.3 `package file` 提供 `Group()` 构造

## 4. 内置 ToolGroup 注册入口

- [x] 4.1 `internal/plugin/builtin.go`：
```go
func RegisterAllBuiltinGroups() {
    RegisterGroup("web", web.Group())
    RegisterGroup("file", file.Group())
}
```
- [x] 4.2 Worker / Gateway main 启动期调用

## 5. ObjectStore 抽象

- [x] 5.1 `internal/storage/objectstore.go`：
```go
type ObjectStore interface {
    Put(ctx, bucket, key string, data []byte, contentType string) (storageURL string, err error)
    Get(ctx, storageURL string) ([]byte, error)
    Delete(ctx, storageURL string) error
}
```
- [x] 5.2 `internal/storage/s3_minio.go`：
  - 用 `minio-go/v7`（同时支持 S3 与 MinIO）
  - 配置 `endpoint`、`access_key`、`secret_key`、`use_ssl`、`region`
- [x] 5.3 启动校验：bucket 不存在则自动创建（开发环境）/ 报错退出（生产环境，配置驱动）

## 6. Skill CRUD handler

- [x] 6.1 `GET /api/skills?source=builtin|organization`：
  - 任意已登录用户可调
  - 默认返回 enabled=TRUE
  - 平台 Admin `?include_disabled=true` 含禁用
- [x] 6.2 `GET /api/skills/{sid}`：
  - 返回元数据 + 通过 `ObjectStore.Get(storage_url)` 拉取的 SKILL.md 全文
- [x] 6.3 `POST /api/skills` (multipart/form-data)：
  - 中间件：登录即可（业务层判 source）
  - 字段：`name`、`description?`、`version?`、文件 `skill_md`
  - 校验 SKILL.md：
    - 大小 ≤ 1MB
    - YAML frontmatter 含 `name` + `description`
    - 正文为 UTF-8 文本
  - 上传到 `s3://skills-bucket/{skill_id}/SKILL.md`
  - INSERT skills_registry，根据调用者 `is_platform_admin` 设 `skill_source = "builtin" or "organization"`
- [x] 6.4 `PUT /api/skills/{sid}` (multipart)：
  - 平台 Admin 可改 builtin；organization 可改自家上传的（按 created_by 校验）
  - 重新上传 SKILL.md → 更新 storage_size / storage_sha256
- [x] 6.5 `DELETE /api/skills/{sid}`：
  - 引用检查：`SELECT COUNT(*) FROM agent_skills WHERE skill_id=?`
  - > 0 → 409 `resource_in_use`，body 含 agent_id 列表
  - 平台 Admin `?force=true` 强制：先删 agent_skills 行，再删 storage + skills_registry 行

## 7. MCP Server CRUD handler

- [x] 7.1 `GET /api/mcp-servers`：
  - 任意已登录用户
  - 返回 enabled=TRUE
- [x] 7.2 `POST /api/mcp-servers`：
  - 中间件：`RequirePlatformAdmin`
  - 校验 transport_type ∈ {stdio, sse, streamable_http}
  - stdio → 校验 command 非空
  - sse / streamable_http → 校验 server_url 是合法 URL
  - 如 body 含 `headers` 中带认证字段 → 加密存（用 `crypto.AESGCM` + 标记字段名为加密）
- [x] 7.3 `PUT /api/mcp-servers/{id}`：
  - 同 POST 校验
  - 允许改任意字段（除 mcp_server_id）
- [x] 7.4 `DELETE /api/mcp-servers/{id}`：
  - 引用检查（`agent_mcp_servers`）
  - 同 Skill 行为：默认 409，`?force=true` 强制

## 8. Agent 能力关联 handler

- [x] 8.1 `PUT /api/agents/{name}/skills`：
  - 中间件：`RequireAgentRole("admin","write")`
  - body `[skill_id, ...]`
  - 事务内：DELETE 旧关联 + 批量 INSERT 新关联
  - 校验所有 skill_id 存在且 enabled
  - 同时调用 `loader.InvalidateAgent(agent_id)` + Redis Pub `agent:{id}:invalidate`
- [x] 8.2 `PUT /api/agents/{name}/mcp-servers`：
  - 同上，对 mcp_servers
  - body 可携带 `override_config`：`[{mcp_server_id, override_config?}]`
- [x] 8.3 `PATCH /api/agents/{name}/tool-groups`：
  - 中间件：`RequireAgentRole("admin","write")`
  - body `{tool_groups: null | [] | ["web","file"]}`
  - 校验非空数组中每项在 `tool.ListGroups()` 内
  - 更新 `agents.tool_groups` JSONB 字段
  - 触发缓存失效

## 9. LoadCapabilities 加载函数

- [x] 9.1 `internal/plugin/loader.go`：
```go
type AgentCapabilities struct {
    ToolGroups []ToolGroup
    Skills     []SkillBundle    // 含 SKILL.md 文本
    MCPServers []MCPServerCfg   // 含解密后 headers
}

func LoadCapabilities(ctx, store, objectStore, agentID) (*AgentCapabilities, error)
```
- [x] 9.2 流程（按 spec § "Worker 加载 Agent 能力"）：
  1. SELECT agents 拿 tool_groups / skills / mcp_servers JSONB
  2. 解析三个字段语义（null / [] / [...])
  3. 按 `tool_groups` 字段过滤 `tool.ListGroups()`
  4. SELECT JOIN agent_skills + skills_registry WHERE enabled
  5. SELECT JOIN agent_mcp_servers + mcp_servers WHERE enabled
  6. 合并 override_config
  7. 通过 ObjectStore 拉 SKILL.md（并行加载）
  8. 解密 mcp_servers.headers 中加密字段
- [x] 9.3 LRU 缓存：
  - Key: agent_id
  - Value: AgentCapabilities
  - 容量 1024, TTL 60s
  - `Invalidate(agent_id)` 立即清
- [x] 9.4 Redis Pub/Sub 频道 `agent:{id}:invalidate`：
  - Worker 进程 subscribe，收到消息后调 `Invalidate`
  - Gateway 在能力关联 handler 完成写后 Publish

## 10. SKILL.md 校验

- [x] 10.1 `internal/plugin/skill_validator.go`：
  - 解析 YAML frontmatter
  - 校验含 `name`、`description` 两字段
  - 内容是合法 UTF-8 且大小 ≤ 1MB
- [x] 10.2 计算 SHA-256 + size 存表

## 11. 错误码

- [x] 11.1 错误码：
  - `skill_invalid` (400)：YAML frontmatter 缺失字段
  - `skill_too_large` (413)：> 1MB
  - `skill_not_found` (404)
  - `mcp_invalid_transport` (400)
  - `mcp_invalid_url` (400)
  - `resource_in_use` (409)
  - `tool_group_unknown` (400)：tool_groups 含未注册组名

## 12. 测试

- [x] 12.1 `toolgroup_test.go`：注册 / 取出 / 重名 panic
- [x] 12.2 `web/search_test.go` / `fetch_test.go`：mock HTTP server
- [x] 12.3 `file/read_write_test.go`：沙盒目录限制
- [x] 12.4 `skill_handler_test.go`：上传合法 / 超大 / 缺字段
- [x] 12.5 `loader_test.go`：完整三态语义验证（null / [] / ["x"]）
- [x] 12.6 缓存失效集成测试（PG + Redis）

## 13. 集成测试

- [x] 13.1 testcontainers PG + Redis + MinIO：
  - 上传 SKILL → 关联 Agent → LoadCapabilities 拿到内容
  - 改 Agent skills 列表 → Pub/Sub → 缓存失效 → 重新加载

## 14. 文档

- [x] 14.1 docs/operations.md：MinIO/S3 bucket 命名 + IAM 策略最小权限
- [x] 14.2 docs/skill-authoring.md：SKILL.md 模板与最佳实践
- [x] 14.3 docs/mcp-integration.md：注册 stdio / sse / streamable_http 的示例
