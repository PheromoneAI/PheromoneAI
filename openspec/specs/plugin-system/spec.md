# plugin-system Specification

## Purpose

定义 Agent 能力的全局注册表与按 Agent 隔离的配置模型，让不同 Agent 启用不同的 Tool / Skill / MCP Server，通过数据表配置驱动而非运行时插件加载。配置变更不需要重启服务。

详细背景见 `docs/design/07-plugin-system.md`。

## Requirements

### Requirement: Skill 注册表数据模型

系统 SHALL 使用 `skills_registry` 表作为全局 Skill Hub，存储 Skill 元数据；Skill 内容（SKILL.md 文件，纯 Markdown + YAML frontmatter）通过 `storage_url` 指向 S3/MinIO 或其他存储后端。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| skill_id | VARCHAR(64) | 是 | 主键 |
| name | VARCHAR(64) | 是 | Skill 标识，UNIQUE |
| description | TEXT | 否 | 描述 |
| version | VARCHAR(16) | 否 | 默认 `1.0.0` |
| skill_source | VARCHAR(16) | 是 | `builtin` / `custom` / `organization` |
| storage_url | VARCHAR(1024) | 是 | SKILL.md 存储路径，如 `s3://skills-bucket/skills/content-style/SKILL.md` |
| storage_size | BIGINT | 否 | 内容字节数 |
| storage_sha256 | VARCHAR(64) | 否 | 内容 SHA-256 |
| license | VARCHAR(64) | 否 | 协议 |
| compatibility | VARCHAR(500) | 否 | 兼容性说明 |
| allowed_tools | JSONB | 否 | 该 Skill 允许使用的 Tool 列表，默认 `[]` |
| enabled | BOOLEAN | 是 | 默认 TRUE |
| created_by | VARCHAR(64) | 否 | 创建者 user_id |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |

索引：`ix_skills_enabled(enabled) WHERE enabled = TRUE`。

#### Scenario: 创建 Skill

- **WHEN** 平台 Admin（或 Team Admin 上传组织级 Skill）POST `/api/skills`，body 含 `name`、SKILL.md 文件
- **THEN** Gateway 上传 SKILL.md 到 S3/MinIO，得到 `storage_url`
- **AND** 计算 SHA-256 和 size，插入 `skills_registry` 行
- **AND** `skill_source` 按调用者类型自动判定（平台 Admin → `builtin`，Team 用户 → `organization`）

#### Scenario: Skill 内容是纯 Markdown

- **WHEN** Skill 内容被读取
- **THEN** 内容 SHALL 是纯文本 Markdown + YAML frontmatter
- **AND** 不是可执行代码、二进制包或 Docker 镜像
- **AND** YAML frontmatter 至少包含 `name`、`description` 两个字段

---

### Requirement: MCP Server 注册表数据模型

系统 SHALL 使用 `mcp_servers` 表作为全局 MCP Server Hub，支持 `stdio`、`sse`、`streamable_http` 三种传输方式。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| mcp_server_id | VARCHAR(64) | 是 | 主键 |
| name | VARCHAR(128) | 是 | UNIQUE |
| description | TEXT | 否 | 描述 |
| transport_type | VARCHAR(16) | 是 | `stdio` / `sse` / `streamable_http` |
| command | VARCHAR(256) | 否 | stdio 模式的命令 |
| args | JSONB | 否 | stdio 模式的参数数组，默认 `[]` |
| env | JSONB | 否 | stdio 模式的环境变量，默认 `{}` |
| server_url | VARCHAR(512) | 否 | sse / streamable_http 的 URL |
| headers | JSONB | 否 | http 请求头，默认 `{}` |
| oauth_config | JSONB | 否 | 可选 OAuth 配置 |
| callback_enabled | BOOLEAN | 否 | 是否支持异步回调，默认 FALSE |
| callback_param_name | VARCHAR(64) | 否 | 异步回调时拼接的参数名 |
| tool_search_enabled | BOOLEAN | 否 | 是否启用工具按需搜索，默认 FALSE |
| enabled | BOOLEAN | 是 | 默认 TRUE |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |

索引：`ix_mcp_enabled(enabled) WHERE enabled = TRUE`。

#### Scenario: 注册 stdio MCP Server

- **WHEN** 平台 Admin POST `/api/mcp-servers`，body 含 `transport_type="stdio"`、`command`、`args`
- **THEN** 校验 `command` 非空，插入 `mcp_servers` 行

#### Scenario: 注册 SSE MCP Server

- **WHEN** 平台 Admin POST `/api/mcp-servers`，body 含 `transport_type="sse"`、`server_url`
- **THEN** 校验 `server_url` 是合法 URL，插入行
- **AND** 如含 `headers` 中的认证密钥，则字段加密存储（AES-256-GCM）

#### Scenario: 异步回调标记

- **WHEN** 某 MCP Server 提供"异步任务"接口（如长任务提交后回调）
- **THEN** 注册时设置 `callback_enabled=TRUE` + `callback_param_name="callback_url"`
- **AND** Worker 调用该 MCP 工具时自动拼接 callback URL（详见 `async-callback` spec）

---

### Requirement: Agent 能力关联表

系统 SHALL 通过多对多关联表将 Agent 与 Skill / MCP Server 关联，并在 `agents` 表通过 JSONB 字段控制启用范围。

#### `agent_skills` 表

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| agent_id | VARCHAR(64) | 是 | 外键，ON DELETE CASCADE |
| skill_id | VARCHAR(64) | 是 | 外键，ON DELETE CASCADE |
| load_strategy | VARCHAR(16) | 否 | `on_demand` / `preload`，默认 `on_demand` |
| created_at | TIMESTAMPTZ | 是 | |

主键 `(agent_id, skill_id)`。

#### `agent_mcp_servers` 表

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| agent_id | VARCHAR(64) | 是 | 外键，ON DELETE CASCADE |
| mcp_server_id | VARCHAR(64) | 是 | 外键，ON DELETE CASCADE |
| override_config | JSONB | 否 | 按 Agent 覆盖 MCP 参数（如 env、headers），默认 null |
| created_at | TIMESTAMPTZ | 是 | |

主键 `(agent_id, mcp_server_id)`。

#### Scenario: Agent 加载 Skill 时 override 不重叠

- **WHEN** Agent A 关联 MCP Server M，`override_config = {"env": {"API_KEY": "xxx"}}`
- **AND** `mcp_servers.env = {"DEFAULT_TIMEOUT": "30s"}`
- **THEN** Worker 加载 M 时合并：以 `mcp_servers.env` 为基底，用 `override_config` 覆盖同名 key
- **AND** 最终 env = `{"DEFAULT_TIMEOUT": "30s", "API_KEY": "xxx"}`

---

### Requirement: Agent 能力字段语义

系统 SHALL 在 `agents` 表通过三个 JSONB 字段（`tool_groups` / `skills` / `mcp_servers`）控制 Agent 启用哪些能力，遵循统一三态语义。

| 值 | 含义 |
|----|------|
| `null` | 继承全局所有可用能力 |
| `[]`（空数组） | 不启用任何 |
| `["a", "b"]` | 仅启用指定的 |

#### Scenario: tool_groups = null 启用全部

- **WHEN** Agent A `tool_groups = NULL`
- **THEN** Worker 加载 A 时启用所有已注册 Tool Group（如 `web`、`file`）
- **AND** 不依赖 `agent_skills` / `agent_mcp_servers` 多对多表

#### Scenario: tool_groups = [] 不启用任何 Tool

- **WHEN** Agent A `tool_groups = '[]'::jsonb`
- **THEN** Worker 加载 A 时不注册任何内置 Tool
- **AND** A 仍可使用 Skill 中的指令性能力（如果未禁用）

#### Scenario: tool_groups = ["web"] 仅启用指定

- **WHEN** Agent A `tool_groups = '["web"]'::jsonb`
- **THEN** Worker 加载 A 时仅注册 `web` 组下的工具（`web_search`、`fetch_url`）
- **AND** 不注册 `file` 组工具

#### Scenario: skills / mcp_servers 字段语义相同

- **WHEN** Agent `skills = NULL`
- **THEN** 通过 `agent_skills` 多对多关联表加载所有显式关联的 Skill
- **AND** 不自动加载所有 `skills_registry.enabled=TRUE` 的 Skill（仅 `tool_groups` 走全局默认）

> **注**：D7 文档原表述"null = 全部"是简化说法。实际语义：`tool_groups=null` 启用所有 Tool Group（Tool 是代码注册的，"全部"含义清晰）；`skills=null` 和 `mcp_servers=null` 等价于"按 `agent_skills` / `agent_mcp_servers` 关联表加载"（必须显式关联，避免无意启用所有 Skill）。

---

### Requirement: Tool 注册接口

系统 SHALL 在 Worker 编译时通过 `tool.RegisterGroup(name, group)` 注册全局 Tool Group，每个 Tool 实现 eino `tool.BaseTool` 接口（含 `InvokableTool` 或 `StreamableTool`）。

```go
type ToolGroup struct {
    Name        string
    Description string
    Tools       []tool.BaseTool
}

func RegisterGroup(name string, group ToolGroup) { ... }
func GetGroup(name string) (ToolGroup, bool) { ... }
func ListGroups() []ToolGroup { ... }
```

#### Scenario: 编译时注册

- **WHEN** Worker 启动
- **THEN** 通过 `init()` 函数注册以下默认 Tool Group：
  - `web`：含 `web_search`、`fetch_url`
  - `file`：含 `read_file`、`write_file`
- **AND** 注册顺序不影响功能（按 name 索引）

#### Scenario: 重名注册报错

- **WHEN** 两次调用 `tool.RegisterGroup("web", ...)`
- **THEN** 第二次 panic，错误信息 `duplicate tool group: web`
- **AND** Worker 启动失败（开发期可发现错误，生产期不应出现）

---

### Requirement: Worker 加载 Agent 能力

系统 SHALL 提供 `LoadCapabilities(ctx, agentID) (*AgentCapabilities, error)` 函数，按 Agent 配置加载 Tool / Skill / MCP Server，传递给 eino runner。

#### Scenario: 完整加载流程

- **WHEN** Worker 拿到一个待执行的 run
- **THEN** 依序：
  1. SELECT * FROM `agents` WHERE `agent_id = ?` 得到 `tool_groups` / `skills` / `mcp_servers` 字段
  2. 按 `tool_groups` 过滤 `tool.ListGroups()` 得到本次 run 的 Tool 列表
  3. SELECT FROM `agent_skills` JOIN `skills_registry` WHERE `agent_id = ?` AND `enabled = TRUE` 得到 Skill 列表
  4. SELECT FROM `agent_mcp_servers` JOIN `mcp_servers` WHERE `agent_id = ?` AND `enabled = TRUE` 得到 MCP 列表
  5. 合并 `agent_mcp_servers.override_config` 到 MCP 配置
  6. 实例化 eino `skill.Backend` 用 SkillStore 读 SKILL.md
  7. 通过 `adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{ToolsConfig: ..., Skills: ..., Model: ...})` 构建 Agent

#### Scenario: 加载耗时缓存

- **WHEN** Worker 在 60s 内多次加载同一 `agent_id`
- **THEN** Worker 进程内 LRU 缓存 `AgentCapabilities`，命中则直接返回
- **AND** Agent 配置更新后通过 Redis Pub/Sub 通知缓存失效（频道 `agent:{id}:invalidate`）

---

### Requirement: 动态热加载

系统 SHALL 在 Skill / MCP Server / Agent 能力配置变更后，下一个 Run 加载时自动生效，无需重启 Worker。

#### Scenario: Skill 新增

- **WHEN** 平台 Admin 调用 `POST /api/skills` 新增一个 Skill
- **THEN** 该 Skill 立即出现在所有 Team 的可选 Skill 列表中
- **AND** Agent Admin 可立即将该 Skill 关联到 Agent（`agent_skills` 行插入）
- **AND** 该 Agent 的下一个 run 加载时即包含此 Skill

#### Scenario: MCP Server 禁用

- **WHEN** 平台 Admin PATCH `mcp_servers.enabled = FALSE`
- **THEN** 下一次 Worker 加载流程跳过该 MCP Server
- **AND** 不影响正在进行中的 run（run 加载期间已读到的配置不被覆盖）

#### Scenario: Tool 启用/禁用

- **WHEN** 想停用 `web` 组工具
- **THEN** Agent Admin 修改 Agent `tool_groups` 不含 `web` 即可（如改成 `["file"]` 或 `[]`）
- **AND** 不需要重新编译或重启 Worker

---

### Requirement: 注册表管理 API

系统 SHALL 提供以下 API，权限按调用 scope 区分。

#### Scenario: Skill 管理端点

- **GIVEN** Skill 是全局注册表
- **THEN** 系统提供：
  - `GET /api/skills?source=builtin|organization` — 列出可用 Skill（任意已登录用户）
  - `GET /api/skills/{sid}` — Skill 详情（含 SKILL.md 全文）
  - `POST /api/skills` — 注册 Skill（平台 Admin / Team Admin 上传 organization 级）
  - `PUT /api/skills/{sid}` — 更新 Skill 元数据或重新上传内容
  - `DELETE /api/skills/{sid}` — 删除 Skill（先检查无 Agent 引用）

#### Scenario: MCP Server 管理端点

- **GIVEN** MCP Server 是全局注册表
- **THEN** 系统提供：
  - `GET /api/mcp-servers` — 列出（任意已登录用户）
  - `POST /api/mcp-servers` — 注册（平台 Admin）
  - `PUT /api/mcp-servers/{id}` — 更新（平台 Admin）
  - `DELETE /api/mcp-servers/{id}` — 删除（平台 Admin，需无 Agent 引用）

#### Scenario: Agent 能力关联端点

- **GIVEN** Agent 级配置
- **THEN** 系统提供：
  - `PUT /api/agents/{name}/skills` — 设置 Skill 列表（Agent Admin/Write），body `[skill_id, ...]`
  - `PUT /api/agents/{name}/mcp-servers` — 设置 MCP 列表
  - `PATCH /api/agents/{name}/tool-groups` — 设置 `tool_groups` 字段

---

### Requirement: 删除前引用检查

系统 SHALL 在删除 Skill 或 MCP Server 前检查是否有 Agent 引用，避免悬空。

#### Scenario: 引用存在时拒绝删除

- **WHEN** 调用 `DELETE /api/skills/{sid}` 或 `/api/mcp-servers/{id}`
- **AND** 关联表中存在引用行
- **THEN** 返回 409 Conflict，错误码 `resource_in_use`
- **AND** 响应 body 列出引用的 Agent 名称数组（最多 20 条）

#### Scenario: 强制删除（管理员）

- **WHEN** 平台 Admin 调用 `DELETE` 带 `?force=true` 参数
- **THEN** 在事务内先删除所有 `agent_skills` / `agent_mcp_servers` 关联行
- **AND** 再删除注册表行
- **AND** 写一条 WARN 日志记录被强制清理的 Agent 列表
