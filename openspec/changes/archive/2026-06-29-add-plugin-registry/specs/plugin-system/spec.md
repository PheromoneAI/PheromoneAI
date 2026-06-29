# Spec Delta: plugin-system

## ADDED Requirements

### Requirement: ToolGroup 显式注册入口

系统 SHALL 提供 `RegisterAllBuiltinGroups()` 函数，由 Gateway 与 Worker main 启动期显式调用，注册所有 v0.1 内置 Tool Group。

#### Scenario: 启动注册

- **WHEN** 进程启动且 HTTP server 启动前
- **THEN** 调用 `plugin.RegisterAllBuiltinGroups()`
- **AND** 至少注册 `web`、`file` 两组
- **AND** 注册顺序不影响后续 `tool.ListGroups()` 结果

#### Scenario: 重名注册 panic

- **WHEN** 同一名称的 Group 被调用两次 `RegisterGroup`
- **THEN** 第二次调用 panic，错误信息 `duplicate tool group: <name>`
- **AND** 进程崩溃（开发期暴露错误，生产期不应出现）

#### Scenario: 未注册组在 `tool_groups` 写入时拒绝

- **WHEN** Agent 写入 `tool_groups = ["unknown"]`
- **AND** `unknown` 未在 `tool.ListGroups()` 中
- **THEN** PATCH/POST handler 返回 400，错误码 `tool_group_unknown`

### Requirement: 内置 Web Tool Group

系统 SHALL 实现 `web` Tool Group，包含 `web_search` 与 `fetch_url` 两个 Tool，并在 `fetch_url` 中拒绝内网 / 元数据 / 链路本地地址。

#### Scenario: web_search 接口

- **WHEN** Agent 调用 `web_search(query="...", max_results=5)`
- **THEN** 返回数组 `[{title, url, snippet}]`，最多 5 条
- **AND** 后端检索源（SerpAPI / Bing CSE 等）由 `config.yaml` 配置；未配置时返回空数组 + WARN 日志

#### Scenario: fetch_url SSRF 防护

- **WHEN** Agent 调用 `fetch_url(url)`
- **AND** url 解析后的 IP 是 私有网段 / 127.x / 169.254.x / 链路本地 / IPv6 ULA
- **THEN** 拒绝请求，工具返回 error `fetch_url_blocked: target_not_allowed`
- **AND** 实际 dial 时的 IP（DNS rebinding 防御）二次校验

#### Scenario: fetch_url 内容截断

- **WHEN** 目标 URL 返回超过 `max_length`（默认 8192 字符）
- **THEN** 截断返回，并标记 `truncated=true`

### Requirement: 内置 File Tool Group 沙盒

系统 SHALL 在 `file` Tool Group 中将 `read_file` / `write_file` 限制在 Worker 配置的 `sandbox_root/{run_id}/` 目录内。

#### Scenario: 路径穿越拒绝

- **WHEN** Agent 调用 `read_file(path="../../etc/passwd")`
- **THEN** Tool 校验 `filepath.Clean` 结果是否仍在 `sandbox_root/{run_id}/` 前缀内
- **AND** 不在 → 返回 error `path_escape_denied`

#### Scenario: 绝对路径拒绝

- **WHEN** Agent 调用 `read_file(path="/etc/passwd")`
- **THEN** Tool 拒绝，返回 error `absolute_path_denied`

#### Scenario: 文件大小限制

- **WHEN** `read_file` 读取超过 1MB 的文件
- **THEN** 仅返回前 1MB 内容，标记 `truncated=true`

### Requirement: ObjectStore 抽象与 S3/MinIO 适配

系统 SHALL 在 `internal/storage` 提供 `ObjectStore` 接口，使用 `minio-go/v7` 实现 S3 / MinIO 双适配，启动期校验 bucket 可用性。

#### Scenario: 接口

- **GIVEN** `ObjectStore` 接口
- **THEN** SHALL 包含方法：
  - `Put(ctx, bucket, key, data, contentType) (storageURL, error)`
  - `Get(ctx, storageURL) ([]byte, error)`
  - `Delete(ctx, storageURL) error`

#### Scenario: 启动校验

- **WHEN** 进程启动连接对象存储
- **THEN** 校验配置的 bucket 存在
- **AND** 开发环境（`OBJECT_STORE_AUTO_CREATE=true`）自动创建
- **AND** 生产环境不存在则 `slog.Error` + 退出码 2

### Requirement: Skill CRUD Handler

系统 SHALL 提供 Skill 注册表 HTTP handler，上传 SKILL.md 到对象存储，最大 1MB，YAML frontmatter 必须含 name + description。

#### Scenario: 上传 Skill 体积超限

- **WHEN** POST `/api/skills` 上传文件 > 1MB
- **THEN** 返回 413，错误码 `skill_too_large`
- **AND** 不写入 DB / 不上传 ObjectStore

#### Scenario: YAML frontmatter 缺失

- **WHEN** SKILL.md 不含合法 YAML frontmatter 或 frontmatter 缺 `name` / `description`
- **THEN** 返回 400，错误码 `skill_invalid`，message 指明缺失字段

#### Scenario: 上传成功

- **WHEN** POST 上传通过校验
- **THEN** Gateway：
  1. 计算 SHA-256 + size
  2. 调 `ObjectStore.Put("skills-bucket", "{skill_id}/SKILL.md", data, "text/markdown")` 得到 `storage_url`
  3. INSERT skills_registry，按调用者 `is_platform_admin` 决定 `skill_source`
- **AND** 返回 201 + `skill_id`

#### Scenario: 平台 Admin 上传 builtin

- **WHEN** 平台 Admin POST `/api/skills`
- **THEN** `skill_source = "builtin"`

#### Scenario: 普通 Team Admin 上传 organization

- **WHEN** 非平台 Admin POST `/api/skills`
- **THEN** `skill_source = "organization"`
- **AND** 记录 `created_by = user_id`，仅创建者或平台 Admin 可改/删

#### Scenario: 详情拉取内容

- **WHEN** GET `/api/skills/{sid}`
- **THEN** Gateway 调 `ObjectStore.Get(storage_url)` 拉取 SKILL.md
- **AND** 返回元数据 + 全文（字段 `content`，字符串）

#### Scenario: 删除引用检查

- **WHEN** DELETE `/api/skills/{sid}`
- **AND** `agent_skills` 表存在引用
- **THEN** 返回 409，错误码 `resource_in_use`
- **AND** body 含 `agents: [{agent_id, name}, ...]` 最多 20 条

#### Scenario: 强制删除审计

- **WHEN** 平台 Admin DELETE `?force=true`
- **THEN** 事务内：DELETE agent_skills 行 + DELETE storage 对象 + DELETE skills_registry 行
- **AND** 写 `slog.Warn("skill_force_deleted", skill_id, removed_agent_links)` 审计日志

### Requirement: MCP Server CRUD Handler

系统 SHALL 提供 MCP Server 注册表 HTTP handler，仅平台 Admin 可写，敏感 headers 字段写入时加密。

#### Scenario: 注册 stdio MCP

- **WHEN** 平台 Admin POST `/api/mcp-servers`，body 含 `transport_type="stdio"`、`command`
- **THEN** 校验 `command` 非空、`args` 是数组
- **AND** INSERT mcp_servers

#### Scenario: 注册 SSE MCP

- **WHEN** 平台 Admin POST，`transport_type="sse"`、`server_url`
- **THEN** 校验 `server_url` 是 `http://` 或 `https://` 开头的合法 URL
- **AND** body 中 `headers["Authorization"]` 等敏感字段自动加密为 `{"_encrypted": true, "value": "<cipher>"}` 后存入 JSONB

#### Scenario: 敏感 headers 字段白名单

- **WHEN** body 含 headers
- **THEN** 系统按白名单大小写不敏感识别加密字段：`Authorization`、`X-API-Key`、`X-Auth-Token`、`Cookie`
- **AND** 白名单外字段明文存储

#### Scenario: 删除引用检查

- **WHEN** DELETE `/api/mcp-servers/{id}`
- **AND** `agent_mcp_servers` 表存在引用
- **THEN** 返回 409 `resource_in_use`，body 含引用 Agent 列表

### Requirement: Agent 能力关联 Handler

系统 SHALL 提供三个 Agent 能力关联端点，写操作完成后调用 `loader.Invalidate(agent_id)` 并通过 Redis Pub/Sub 广播失效。

#### Scenario: PUT skills 全量替换

- **WHEN** Agent Admin/Write PUT `/api/teams/{tid}/agents/{name}/skills`，body `[skill_id_1, skill_id_2]`
- **THEN** 在事务内：DELETE FROM agent_skills WHERE agent_id=? + 批量 INSERT 新关联
- **AND** 校验每个 skill_id 在 `skills_registry` 存在且 enabled，否则 400 `skill_not_found`
- **AND** 写完后调用 `loader.Invalidate(agent_id)`
- **AND** Redis PUBLISH `agent:{id}:invalidate`

#### Scenario: PUT mcp-servers 携带 override

- **WHEN** PUT `/api/teams/{tid}/agents/{name}/mcp-servers`，body `[{mcp_server_id, override_config?}]`
- **THEN** 同 skills 流程，但 INSERT agent_mcp_servers 含 override_config JSONB
- **AND** 校验每个 mcp_server_id 存在且 enabled

#### Scenario: PATCH tool-groups

- **WHEN** PATCH `/api/teams/{tid}/agents/{name}/tool-groups`，body `{tool_groups: null | [] | ["web"]}`
- **THEN** 非 null 数组中每项 SHALL 在 `tool.ListGroups()` 中存在
- **AND** 不存在的组 → 400 `tool_group_unknown`
- **AND** 更新 `agents.tool_groups` JSONB 字段
- **AND** 触发缓存失效（同上）

### Requirement: LoadCapabilities 加载流程

系统 SHALL 在 Worker 提供 `LoadCapabilities(ctx, agentID) (*AgentCapabilities, error)` 函数，封装能力配置 + Skill 内容 + MCP 解密的完整加载，结果按 agent_id 进 LRU 缓存。

#### Scenario: 三态字段语义

- **WHEN** Agent `tool_groups = NULL`
- **THEN** 加载所有已注册 Tool Group

- **WHEN** Agent `tool_groups = []` (空数组)
- **THEN** 加载 0 个 Tool Group

- **WHEN** Agent `tool_groups = ["web"]`
- **THEN** 仅加载 `web` 组（若 web 未注册 → 跳过 + WARN 日志，不报错）

#### Scenario: skills / mcp_servers 通过关联表

- **WHEN** `skills` JSONB 字段为 NULL
- **THEN** 通过 `agent_skills` 关联表加载所有 enabled Skill
- **AND** 不自动加载所有 `skills_registry.enabled=TRUE` 的 Skill

#### Scenario: SKILL.md 内容并行加载

- **WHEN** Agent 关联多个 Skill
- **THEN** Worker 并行调用 `ObjectStore.Get(storage_url)` 拉取每个 SKILL.md
- **AND** 任一拉取失败时该 Skill 跳过 + WARN 日志，其他 Skill 不受影响

#### Scenario: MCP headers 解密

- **WHEN** mcp_servers.headers 含 `{"_encrypted": true, "value": "..."}` 的字段
- **THEN** Worker 调 `DecryptAPIKey` 解密
- **AND** 传给 MCP client 的 headers 是明文

#### Scenario: override_config 合并

- **WHEN** agent_mcp_servers.override_config 非 null
- **THEN** Worker 用 `mcp_servers.env` / `headers` 为基底，按 key 合并 override
- **AND** 同名 key 优先 override 值

#### Scenario: LRU 缓存命中

- **WHEN** 60 秒内对同一 agent_id 重复 `LoadCapabilities`
- **THEN** 第二次起从内存返回 `AgentCapabilities`
- **AND** 不查 DB / 不拉 ObjectStore / 不解密

#### Scenario: Pub/Sub 失效

- **GIVEN** Worker 启动时 SUBSCRIBE `agent:*:invalidate`
- **WHEN** 收到 `agent:{id}:invalidate` 消息
- **THEN** Worker 调 `loader.Invalidate(id)` 清除该 agent_id 的缓存项

### Requirement: 错误码

系统 SHALL 在插件子域使用统一错误码：

#### Scenario: 错误码集合

- **WHEN** 插件 API 错误发生
- **THEN** 错误码 ∈ 下列集合：
  - `skill_invalid` (400)
  - `skill_too_large` (413)
  - `skill_not_found` (404)
  - `mcp_invalid_transport` (400)
  - `mcp_invalid_url` (400)
  - `mcp_not_found` (404)
  - `resource_in_use` (409)
  - `tool_group_unknown` (400)
  - `path_escape_denied` (400) — 仅出现在 file tool 内部
  - `fetch_url_blocked` (400) — 仅出现在 web tool 内部
