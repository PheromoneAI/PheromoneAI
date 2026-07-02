## MODIFIED Requirements

### Requirement: Skill 注册表数据模型

系统 SHALL 使用 `skills_registry` 表作为全局 Skill Hub，存储 Skill 元数据；Skill 内容（SKILL.md 文件，纯 Markdown + YAML frontmatter）通过 `storage_url` 指向 S3/MinIO 或其他存储后端。

系统 SHALL 通过 `status` 字段表达审核生命周期（`pending` / `published` / `rejected`），与 `enabled`（下架开关）分离：`status='pending'` 表示用户已上传待审核，`status='published'` 表示平台 Admin 审核通过可在 Hub 列表与 Agent 绑定中使用，`status='rejected'` 表示审核驳回；`enabled=FALSE` 表示已发布但被 Admin 临时下架。

| 字段 | 类型 | 必填 | 说明 |
|------|------|:----:|------|
| skill_id | VARCHAR(64) | 是 | 主键 |
| name | VARCHAR(64) | 是 | Skill 标识，UNIQUE |
| description | TEXT | 否 | 描述 |
| version | VARCHAR(16) | 否 | 默认 `1.0.0` |
| skill_source | VARCHAR(16) | 是 | `builtin` / `custom` / `organization` |
| storage_url | VARCHAR(1024) | 是 | SKILL.md 存储路径 |
| storage_size | BIGINT | 否 | 内容字节数 |
| storage_sha256 | VARCHAR(64) | 否 | 内容 SHA-256 |
| license | VARCHAR(64) | 否 | 协议 |
| compatibility | VARCHAR(500) | 否 | 兼容性说明 |
| allowed_tools | JSONB | 否 | 该 Skill 允许使用的 Tool 列表，默认 `[]` |
| enabled | BOOLEAN | 是 | 下架开关，默认 TRUE |
| status | VARCHAR(16) | 是 | 审核状态 `pending`/`published`/`rejected`，默认 `pending` |
| reviewed_by | VARCHAR(64) | 否 | 审核人 user_id |
| reviewed_at | TIMESTAMPTZ | 否 | 审核时间 |
| reject_reason | TEXT | 否 | 驳回原因 |
| created_by | VARCHAR(64) | 否 | 创建者 user_id |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |

索引：`ix_skills_enabled(enabled) WHERE enabled = TRUE`。

#### Scenario: 创建 Skill（用户上传待审核）

- **WHEN** 任何已登录用户 POST `/api/skills`，body 含 `name`、SKILL.md 文件
- **THEN** Gateway 上传 SKILL.md 到 S3/MinIO，得到 `storage_url`
- **AND** 计算 SHA-256 和 size，插入 `skills_registry` 行，`status='pending'`
- **AND** `skill_source` 按调用者类型自动判定（平台 Admin → `builtin` 且 `status='published'` 直发；普通用户 → `organization` 且 `status='pending'`）
- **AND** `created_by` 记录上传者 user_id

#### Scenario: 平台 Admin 上传直发已发布

- **WHEN** 平台 Admin POST `/api/skills`
- **THEN** `skill_source='builtin'` 且 `status='published'`，无需审核即可用

#### Scenario: Skill 内容是纯 Markdown

- **WHEN** Skill 内容被读取
- **THEN** 内容 SHALL 是纯文本 Markdown + YAML frontmatter
- **AND** 不是可执行代码、二进制包或 Docker 镜像
- **AND** YAML frontmatter 至少包含 `name`、`description` 两个字段

#### Scenario: 存量数据兼容

- **WHEN** 执行 migration 0016
- **THEN** 存量 `enabled=TRUE` 的行 SHALL 置 `status='published'`
- **AND** 存量 `skill_source='builtin'` 的行 SHALL 置 `status='published'`

---

### Requirement: MCP Server 注册表数据模型

系统 SHALL 使用 `mcp_servers` 表作为全局 MCP Server Hub，支持 `stdio`、`sse`、`streamable_http` 三种传输方式。

系统 SHALL 通过 `status` 字段表达审核生命周期（`pending` / `published` / `rejected`），语义同 Skill 注册表。`pending` 状态的 MCP Server SHALL NOT 被 Worker 加载。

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
| headers | JSONB | 否 | http 请求头，默认 `{}`（敏感字段加密） |
| oauth_config | JSONB | 否 | 可选 OAuth 配置 |
| callback_enabled | BOOLEAN | 否 | 是否支持异步回调，默认 FALSE |
| callback_param_name | VARCHAR(64) | 否 | 异步回调时拼接的参数名 |
| tool_search_enabled | BOOLEAN | 否 | 是否启用工具按需搜索，默认 FALSE |
| enabled | BOOLEAN | 是 | 下架开关，默认 TRUE |
| status | VARCHAR(16) | 是 | 审核状态 `pending`/`published`/`rejected`，默认 `pending` |
| reviewed_by | VARCHAR(64) | 否 | 审核人 user_id |
| reviewed_at | TIMESTAMPTZ | 否 | 审核时间 |
| reject_reason | TEXT | 否 | 驳回原因 |
| created_by | VARCHAR(64) | 否 | 创建者 user_id |
| created_at | TIMESTAMPTZ | 是 | 创建时间 |
| updated_at | TIMESTAMPTZ | 是 | 更新时间 |

索引：`ix_mcp_enabled(enabled) WHERE enabled = TRUE`。

#### Scenario: 用户上传 stdio MCP Server（待审核）

- **WHEN** 任何已登录用户 POST `/api/mcp-servers`，body 含 `transport_type="stdio"`、`command`、`args`
- **THEN** 校验 `command` 非空，插入 `mcp_servers` 行，`status='pending'`，`created_by` 记上传者
- **AND** 平台 Admin 上传则 `status='published'` 直发

#### Scenario: 用户上传 SSE MCP Server

- **WHEN** 任何已登录用户 POST `/api/mcp-servers`，body 含 `transport_type="sse"`、`server_url`
- **THEN** 校验 `server_url` 是合法 URL，插入行，`status='pending'`（Admin 直发 `published`）
- **AND** 如含 `headers` 中的认证密钥，则字段加密存储（AES-256-GCM）

#### Scenario: pending 不被 Worker 加载

- **WHEN** Worker 执行 `ListEnabledMCPServersForAgent` 加载 Agent 能力
- **THEN** SHALL 只返回 `status='published' AND enabled=TRUE` 的行
- **AND** SHALL NOT 加载任何 `pending` 或 `rejected` 的 MCP Server

#### Scenario: 异步回调标记

- **WHEN** 某 MCP Server 提供"异步任务"接口
- **THEN** 注册时设置 `callback_enabled=TRUE` + `callback_param_name="callback_url"`
- **AND** Worker 调用该 MCP 工具时自动拼接 callback URL（详见 `async-callback` spec）

---

### Requirement: 注册表管理 API

系统 SHALL 提供全局 Skill Hub 和 MCP Server Hub 的管理 API。普通用户可浏览已发布项并上传（待审核），平台 Admin 负责审核与下架。

#### Skill API（`/api/skills`）

| 方法 | 路径 | 权限 | 行为 |
|---|---|---|---|
| GET | `/api/skills` | 任何登录用户 | 列表，默认只返 `status='published' AND enabled=TRUE`；query `scope=mine` 返当前用户上传的全部状态 |
| GET | `/api/skills/:sid` | 任何登录用户 | 详情；非 `published` 且非本人非 Admin → 404 `not_found` |
| POST | `/api/skills` | 任何登录用户 | 上传 `status='pending'`；Admin 直发 `published` |
| PUT | `/api/skills/:sid` | 本人(pending) 或 Admin | 修改；`published` 后本人改需 Admin |
| DELETE | `/api/skills/:sid` | 本人(pending) 或 Admin | 删除（有 Agent 引用时 409 `resource_in_use`，Admin `force=true` 强删） |

#### MCP API（`/api/mcp-servers`）

| 方法 | 路径 | 权限 | 行为 |
|---|---|---|---|
| GET | `/api/mcp-servers` | 任何登录用户 | 列表，默认 `published AND enabled`，不返敏感 headers；`scope=mine` 返本人全状态 |
| GET | `/api/mcp-servers/:id` | 任何登录用户 | 详情；非 Admin 看 redacted headers；非 `published` 非本人 → 404 |
| POST | `/api/mcp-servers` | 任何登录用户 | 上传 `status='pending'`；Admin 直发 `published` |
| PUT | `/api/mcp-servers/:id` | 本人(pending) 或 Admin | 修改 |
| DELETE | `/api/mcp-servers/:id` | 本人(pending) 或 Admin | 删除（有引用 409，Admin force） |

#### Scenario: 普通用户浏览已发布

- **WHEN** 已登录非 Admin 用户 GET `/api/skills`（无 scope）
- **THEN** 返回所有 `status='published' AND enabled=TRUE` 的 Skill
- **AND** SHALL NOT 返回任何 `pending`/`rejected` 项

#### Scenario: 用户查看自己上传的（含待审核）

- **WHEN** 已登录用户 GET `/api/skills?scope=mine`
- **THEN** 返回 `created_by = 当前用户` 的全部状态（pending/published/rejected）Skill

#### Scenario: 上传后待审核

- **WHEN** 普通用户 POST `/api/skills` 上传 SKILL.md
- **THEN** 创建行 `status='pending'`
- **AND** 该项不出现在默认 Hub 列表，不能被 Agent 绑定

#### Scenario: 修改已发布需 Admin

- **WHEN** 普通用户尝试 PUT 自己 `status='published'` 的 Skill
- **THEN** 返回 403 `forbidden`
- **AND** 仅平台 Admin 可修改已发布项

---

### Requirement: Skill CRUD Handler

系统 SHALL 在 `internal/plugin/handler` 实现 Skill CRUD。写权限放开为任何登录用户可上传（`status='pending'`），平台 Admin 上传直发 `published`。修改/删除权限：本人可改/删自己 `pending` 的；`published` 后改需 Admin。

#### Scenario: 普通用户上传

- **WHEN** 普通用户 POST `/api/skills`（multipart：SKILL.md + name/description/version）
- **THEN** 校验 SKILL.md（≤1MB、UTF-8、YAML frontmatter 含非空 name+description）
- **AND** 上传到对象存储，插入行 `status='pending'`、`skill_source='organization'`、`created_by=本人`

#### Scenario: Admin 上传直发

- **WHEN** 平台 Admin POST `/api/skills`
- **THEN** `skill_source='builtin'`、`status='published'`、无 `created_by`

#### Scenario: 本人删除待审核项

- **WHEN** 用户 DELETE 自己 `status='pending'` 的 Skill
- **THEN** 删除成功（含对象存储文件）

#### Scenario: 删除有引用的 Skill

- **WHEN** 删除被某 Agent 引用的 Skill（非 force）
- **THEN** 返回 409 `resource_in_use`，附引用 Agent 列表（≤20）
- **AND** Admin `?force=true` 强制删除

---

### Requirement: MCP Server CRUD Handler

系统 SHALL 实现 MCP Server CRUD。写权限放开为任何登录用户可上传（`pending`），Admin 直发 `published`。MCP 敏感 headers（Authorization / X-API-Key / X-Auth-Token / Cookie）写入加密、读取对非 Admin redacted、Admin 审核时通过 `/api/admin/mcp-servers/:id/full` 解密查看。

#### Scenario: 普通用户上传 MCP

- **WHEN** 普通用户 POST `/api/mcp-servers`
- **THEN** 校验 transport 配置（stdio 需 command；sse/streamable_http 需合法 server_url），否则 400 `invalid_transport_config`
- **AND** 插入行 `status='pending'`、`created_by=本人`，敏感 headers 加密存储

#### Scenario: 非 Admin 看不到敏感 headers

- **WHEN** 非 Admin 用户 GET `/api/mcp-servers/:id`
- **THEN** 敏感 headers 字段返回 `<redacted>`

#### Scenario: Admin 审核看完整配置

- **WHEN** 平台 Admin GET `/api/admin/mcp-servers/:id/full`
- **THEN** 返回解密后的完整 headers 与配置，用于审核判断

---

### Requirement: Agent 能力关联 Handler

系统 SHALL 通过 `PUT /api/teams/:tid/agents/:name/{skills,mcp-servers}` 端点绑定 Agent 能力（全量替换语义）。绑定时 SHALL 校验目标项 `status='published' AND enabled=TRUE`，否则 400。

#### Scenario: 绑定已发布项

- **WHEN** Agent Admin/Write PUT `/api/teams/:tid/agents/:name/skills`，body 为 skill_id 全量数组
- **THEN** 校验每个 skill_id 存在且 `status='published' AND enabled=TRUE`
- **AND** 全量替换关联（DELETE all + INSERT in tx）

#### Scenario: 绑定待审核/下架项被拒

- **WHEN** 绑定数组含 `status='pending'` 或 `enabled=FALSE` 的项
- **THEN** 返回 400 `skill_not_found`（或 `mcp_not_found`），附状态原因

#### Scenario: Agent 详情回显已绑定项

- **WHEN** GET `/api/agents/:name`
- **THEN** `AgentResponse` SHALL 含 `Skills`（name+version）与 `MCPServers`（name）字段
- **AND** 数据来自 `ListAgentSkillRefs`/`ListAgentMCPRefs`

---

### Requirement: Worker 加载 Agent 能力

系统 SHALL 在 Worker 执行 `LoadCapabilities` 时只加载 `status='published' AND enabled=TRUE` 的 Skill 与 MCP Server。

#### Scenario: 加载过滤未发布

- **WHEN** Worker 加载某 Agent 的 skills/mcp
- **THEN** `ListEnabledSkillsForAgent`/`ListEnabledMCPServersForAgent` SHALL 加 `AND status='published'` 条件
- **AND** pending/rejected 项 SHALL NOT 进入 Agent 运行时

---

### Requirement: 错误码

系统 SHALL 对注册表与用户管理返回以下错误码：

| 错误码 | HTTP | 含义 |
|---|---|---|
| `not_found` | 404 | 资源不存在或对当前用户不可见 |
| `forbidden` | 403 | 无权操作（如改别人资产、改已发布项） |
| `skill_not_found` / `mcp_not_found` | 400 | 绑定时目标项不存在或未发布/已下架 |
| `resource_in_use` | 409 | 删除时被引用（附引用列表） |
| `invalid_state` | 409 | 审核非 `pending` 状态的项 |
| `cannot_modify_self` | 403 | 封禁/删除自己或撤销自己的 platform admin |
| `user_banned` | 403 | 封禁用户携带 JWT 访问 |
| `invalid_transport_config` | 400 | MCP transport 配置缺失/非法 |

#### Scenario: 错误码映射

- **WHEN** 用户尝试绑定 `pending` 状态的 Skill 到 Agent
- **THEN** 返回 400 `skill_not_found`
- **WHEN** Admin 审核非 `pending` 状态的项
- **THEN** 返回 409 `invalid_state`
- **WHEN** Admin 封禁自己
- **THEN** 返回 403 `cannot_modify_self`
- **WHEN** 封禁用户携带 JWT 访问
- **THEN** 返回 403 `user_banned`

## ADDED Requirements

### Requirement: 注册表审核与下架 API

系统 SHALL 在 `/api/admin/*`（全部 `RequirePlatformAdmin`）提供 Skill/MCP 的审核、下架、强制删除能力。

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/api/admin/skills` | 全部 Skill（含 pending/rejected） |
| POST | `/api/admin/skills/:sid/review` | 审核 `pending→published/rejected`，body `{action: 'approve'\|'reject', reason?}` |
| PATCH | `/api/admin/skills/:sid/visibility` | 下架/上架 `enabled` |
| DELETE | `/api/admin/skills/:sid` | Admin 强制删除（force） |
| GET | `/api/admin/mcp-servers` | 全部 MCP（含 pending） |
| GET | `/api/admin/mcp-servers/:id/full` | 审核看完整配置（解密 headers） |
| POST | `/api/admin/mcp-servers/:id/review` | 审核 |
| PATCH | `/api/admin/mcp-servers/:id/visibility` | 下架/上架 |
| DELETE | `/api/admin/mcp-servers/:id` | Admin 强制删除 |

#### Scenario: 审核通过

- **WHEN** 平台 Admin POST `/api/admin/skills/:sid/review`，body `{action:'approve'}`
- **THEN** 行 `status='published'`、`reviewed_by`=Admin、`reviewed_at`=now
- **AND** 该项此后对全员可见、可被 Agent 绑定

#### Scenario: 审核驳回

- **WHEN** 平台 Admin POST `/api/admin/skills/:sid/review`，body `{action:'reject', reason:'含危险调用'}`
- **THEN** 行 `status='rejected'`、`reject_reason` 记录原因
- **AND** 上传者可在「我上传的」看到驳回状态与原因

#### Scenario: 审核非 pending 被拒

- **WHEN** Admin 对 `status='published'` 的项发起 review
- **THEN** 返回 409 `invalid_state`

#### Scenario: 下架已发布

- **WHEN** Admin PATCH `/api/admin/skills/:sid/visibility`，body `{enabled:false}`
- **THEN** 行 `enabled=FALSE`
- **AND** 该项从 Hub 列表消失、不能被新 Agent 绑定；已绑定的 Agent 运行时不再加载
