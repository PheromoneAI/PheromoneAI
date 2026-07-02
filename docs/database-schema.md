# 数据库设计结构

> 版本：v0.1.0
> 日期：2026-06-30
> 状态：实际结构（基于 `migrations/0001`–`0016`）

本文档描述 pheromoneai 当前**实际**的数据库结构，内容直接源自 `migrations/` 下的迁移文件 DDL（0001–0016）。
设计意图与迁移背景详见 [`docs/design/08-database-schema.md`](design/08-database-schema.md)；本文档与之互补，并以实际 DDL 为准（设计文档中提到的 `checkpoint_writes`、`store` 等表在实际迁移中并不存在）。

## 目录

- [1. 总览](#1-总览)
- [2. 扩展与约定](#2-扩展与约定)
- [3. 身份与组织层](#3-身份与组织层)
- [4. Agent 平台层](#4-agent-平台层)
- [5. 运行时与事件层](#5-运行时与事件层)
- [6. 评测子系统](#6-评测子系统)
- [7. 配置与渠道占位](#7-配置与渠道占位)
- [8. 迁移历史](#8-迁移历史)
- [9. 索引一览](#9-索引一览)

---

## 1. 总览

pheromoneai 数据库为 PostgreSQL，按职责分为五层。共 28 张业务表 + 1 张 eino 检查点表。

| 层 | 表数量 | 表 |
|----|--------|-----|
| 身份与组织 | 6 | `users`、`user_identities`、`user_mappings`、`teams`、`team_members`、`agent_members` |
| Agent 平台 | 8 | `agents`、`agent_api_tokens`、`skills_registry`、`mcp_servers`、`agent_skills`、`agent_mcp_servers`、`agent_memories`、`agent_quotas`、`agent_channels` |
| 运行时与事件 | 7 | `runs`、`threads_meta`、`run_events`、`feedback`、`run_approvals`、`thread_data`、`checkpoints` |
| 评测 | 6 | `eval_templates`、`eval_scenarios`、`eval_runs`、`eval_run_results`、`eval_step_results`、`eval_share_links` |
| 配置与渠道占位 | 3 | `company_config`、`platform_channels`、`channel_routes`、`team_models` |

### 实体关系图（核心）

```
users ─┬─< user_identities                # B 端：一个 user_id 绑多 (provider, subject)
       ├─< team_members >─ teams          # Team 成员（owner/admin/member）
       └─< agent_members >─ agents        # Agent 级 RBAC（admin/write/read）

teams ─< agents ─┬─< agent_api_tokens     # Bearer + AK/SK 凭证
                 ├─< agent_skills >─ skills_registry
                 ├─< agent_mcp_servers >─ mcp_servers
                 ├─< agent_memories       # pgvector 记忆
                 ├─< agent_quotas         # 配额（1:1）
                 └─< agent_channels       # IM 渠道占位（v0.2）

team_models ── agents.model_name          # 团队级模型池（FK SET NULL）

runs ──(assistant_id, 无 FK)── agents     # 审计保留：Agent 删除不级联 run 历史
runs ─< run_events                        # 事件流（无 FK，独立保留）
runs ─< feedback / run_approvals          # 反馈 / HITL 审批（无 FK）

eval_scenarios ── agents
eval_scenarios ─< eval_runs ─< eval_run_results ─< eval_step_results
eval_runs ─< eval_share_links

user_mappings                             # C 端 IM 渠道用户（与 B 端隔离，无 FK）
```

---

## 2. 扩展与约定

### 2.1 扩展（0001_init）

```sql
CREATE EXTENSION IF NOT EXISTS vector;      -- pgvector，agent_memories.embedding (1536 维 cosine)
CREATE EXTENSION IF NOT EXISTS "uuid-ossp"; -- uuid_generate_v4()
```

### 2.2 命名与设计约定

- **主键**：业务实体用 `VARCHAR(64)` 字符串 ID（如 `u_xxx`、`agent_xxx`、`tm-<base62>`），审计/子表用 `SERIAL`/`BIGSERIAL`。
- **软删除**：`deleted_at TIMESTAMPTZ`（null = 活跃）。`agents`、`teams`、`eval_templates`、`eval_scenarios`、`users` 支持软删除；软删除后名称可复用（部分唯一索引 `WHERE deleted_at IS NULL`）。
- **审计字段**：`created_by`/`updated_by` 为 `VARCHAR(64)` 引用 `users.user_id`，但**故意不加 FK**——允许用户被移除后审计记录悬空（显示为「deleted user」）。
- **无 FK 的引用**（应用层保证一致性）：
  - `runs.assistant_id`、`threads_meta.assistant_id` → `agents.agent_id`（Agent 删除不得抹除 run 历史）
  - `run_events.run_id`、`feedback.run_id`、`run_approvals.run_id` → `runs.run_id`（独立保留策略）
  - `eval_scenarios.template_id` → `eval_templates.template_id`（模板可独立删除，场景已拷贝快照）
- **JSONB 广泛使用**：配置类（`tool_groups`、`extra_config`、`override_config`、`metadata_json`）、测试用例（`steps_json`、`var_sets`）、事件负载（`payload`）。
- **CHECK 约束**：枚举字段（status/role/source/type 等）一律 DB 层 CHECK 兜底。
- **时间**：全部 `TIMESTAMPTZ`，默认 `NOW()`。

---

## 3. 身份与组织层

> 迁移：0002（建表）+ 0015（users 密码登录）+ 0016（users 封禁/软删）+ 0014（team 名唯一）

### B/C 端隔离

```
B 端（平台员工，JWT 认证，key = user_id）: users + user_identities
C 端（IM 渠道终端用户，key = uid）:       user_mappings
```
两套互不共享行：认证读 `user_id`，业务读 `uid`。

### users — B 端平台用户主表

| 列 | 类型 | 说明 |
|----|------|------|
| `user_id` | VARCHAR(64) PK | 内部稳定 user_id，如 `u_xxx`；所有业务表 FK 指向它 |
| `display_name` | VARCHAR(128) | 显示名 |
| `avatar_url` | VARCHAR(512) | 头像 URL |
| `is_platform_admin` | BOOLEAN default FALSE | 平台管理员标志（预置 `u_admin` 为 TRUE，待首次 OIDC 绑定） |
| `created_at` | TIMESTAMPTZ default NOW() | |
| `last_login_at` | TIMESTAMPTZ | 最近成功登录；首次登录前为 null |
| `username` | VARCHAR(64) | 用户名/密码登录句柄（0015 加）；null = 未启用密码登录 |
| `password_hash` | VARCHAR(128) | bcrypt 密码哈希（0015 加）；null = 未设密码 |
| `is_banned` | BOOLEAN default FALSE | 管理员封禁标志（0016 加）；JWT 中间件返回 403 user_banned |
| `banned_at` | TIMESTAMPTZ | 封禁时间（0016 加） |
| `banned_reason` | TEXT | 封禁原因（0016 加） |
| `deleted_at` | TIMESTAMPTZ | 软删除（0016 加）；封禁或软删用户均不可登录 |

- 索引：`ix_users_username` UNIQUE 部分索引 `WHERE username IS NOT NULL`（允许多个 null）
- 种子：0003 预置 `u_admin`（`is_platform_admin=TRUE`，无 identity 绑定）

### user_identities — B 端身份绑定

一个 `user_id` 可绑定多个 `(provider, subject)`。

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | SERIAL PK | |
| `user_id` | VARCHAR(64) NOT NULL FK→users CASCADE | |
| `provider` | VARCHAR(32) | 登录提供方：github / phone / ldap / gitlab ... |
| `subject` | VARCHAR(256) | 提供方作用域内唯一 ID（如 GitHub user id） |
| `display_name` | VARCHAR(128) | |
| `linked_at` | TIMESTAMPTZ default NOW() | |

- 约束：UNIQUE `(provider, subject)`
- 索引：`ix_user_identities_user (user_id)`

### user_mappings — C 端跨来源身份统一

IM 渠道终端用户身份统一，**与 B 端 `user_id` 隔离，无 FK**。

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | SERIAL PK | |
| `uid` | VARCHAR(64) NOT NULL | C 端统一内部用户 id；业务以它为键 |
| `source` | VARCHAR(32) | 来源系统：web / feishu / wechat / dingtalk / kafka |
| `source_user_id` | VARCHAR(256) | 来源系统内原始 id |
| `display_name` | VARCHAR(128) | |
| `linked_at` | TIMESTAMPTZ default NOW() | |
| `linked_by` | VARCHAR(64) | 谁绑定：user / admin / auto |
| `metadata` | JSONB default '{}' | |

- 约束：UNIQUE `(source, source_user_id)`、UNIQUE `(uid, source)`
- 索引：`ix_user_mappings_uid (uid)`

### teams — 组织容器

| 列 | 类型 | 说明 |
|----|------|------|
| `team_id` | VARCHAR(64) PK | |
| `name` | VARCHAR(128) NOT NULL | 名称（活跃 team 内全局唯一，见 0014） |
| `description` | TEXT default '' | |
| `avatar` | VARCHAR(512) | |
| `created_by` | VARCHAR(64) NOT NULL | 创建者 user_id，审计用，**无 FK** |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `deleted_at` | TIMESTAMPTZ | 软删除 |

- 索引：`ix_teams_name` UNIQUE 部分索引 `WHERE deleted_at IS NULL`（0014 加，软删后名称可复用）

### team_members — Team 成员关系

| 列 | 类型 | 说明 |
|----|------|------|
| `team_id` | VARCHAR(64) FK→teams CASCADE | |
| `user_id` | VARCHAR(64) FK→users | |
| `role` | VARCHAR(16) default 'member' | owner / admin / member（CHECK） |
| `joined_at` | TIMESTAMPTZ default NOW() | |

- 主键：`(team_id, user_id)`
- 索引：`ix_team_members_user (user_id)`

### agent_members — Agent 级 RBAC

| 列 | 类型 | 说明 |
|----|------|------|
| `agent_id` | VARCHAR(64) NOT NULL | FK→agents（CASCADE，0004 补加，见下） |
| `user_id` | VARCHAR(64) FK→users | |
| `role` | VARCHAR(16) default 'read' | admin / write / read（CHECK） |
| `added_by` | VARCHAR(64) | |
| `added_at` | TIMESTAMPTZ default NOW() | |

- 主键：`(agent_id, user_id)`
- 索引：`ix_agent_members_user (user_id)`
- **延迟 FK**：0002 建表时 `agents` 表尚未存在，仅建表不加 FK；0004 建 `agents` 后通过 `ALTER TABLE agent_members ADD CONSTRAINT fk_agent_members_agent ... ON DELETE CASCADE` 补全。

---

## 4. Agent 平台层

> 迁移：0004（建 8 张表 + 补 agent_members FK）+ 0008（team_models + 补 agents.model_name FK）+ 0009（tool_groups 允许 null）+ 0016（skills/mcp 审核生命周期）

### agents — Agent 主表 ★核心

| 列 | 类型 | 说明 |
|----|------|------|
| `agent_id` | VARCHAR(64) PK | |
| `name` | VARCHAR(128) NOT NULL | 名称（同 team 内活跃唯一） |
| `description` | TEXT default '' | |
| `soul` | TEXT default '' | Agent 人格定义 |
| `avatar` | VARCHAR(512) | |
| `model_name` | VARCHAR(128) | 引用 `team_models.id`（FK SET NULL，0008 补加）；**非 name**，重命名不改指向 |
| `tool_groups` | JSONB default '[]' | 三态（0009 改为可 null）：null=加载全部 / []=不加载 / [...]=子集 |
| `thinking_enabled` | BOOLEAN default TRUE | |
| `reasoning_effort` | VARCHAR(10) default 'medium' | low / medium / high（CHECK） |
| `status` | VARCHAR(16) default 'draft' | draft / published / disabled / archived（CHECK） |
| `team_id` | VARCHAR(64) NOT NULL FK→teams | |
| `visibility` | VARCHAR(16) default 'private' | private / public（CHECK） |
| `subagent_enabled` | BOOLEAN default TRUE | |
| `max_concurrent_subagents` | INTEGER default 3 | |
| `agent_card` | JSONB | A2A Agent Card JSON |
| `extra_config` | JSONB default '{}' | |
| `created_by` | VARCHAR(64) NOT NULL | 审计用，**无 FK** |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `deleted_at` | TIMESTAMPTZ | 软删除 |

- 索引：
  - `ix_agents_team (team_id)`
  - `ix_agents_status` 部分索引 `WHERE status = 'published'`（热路径：列出已发布 Agent）
  - `ix_agents_visibility` 部分索引 `WHERE status = 'published' AND visibility = 'public'`（平台目录）
  - `ix_agents_team_name` UNIQUE 部分索引 `(team_id, name) WHERE deleted_at IS NULL`（软删后名称可复用）

### agent_api_tokens — Agent API 凭证

承载 Bearer Token + AK/SK 两种凭证，**明文从不存储**。

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | VARCHAR(64) PK | |
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `token_type` | VARCHAR(16) | bearer / aksk（CHECK） |
| `token_name` | VARCHAR(128) | |
| `token_prefix` | VARCHAR(16) | Bearer 前缀（展示用） |
| `token_hash` | VARCHAR(128) | Bearer 的 SHA-256 哈希；aksk 时为 null |
| `scopes` | JSONB default '["runs:create","runs:read"]' | |
| `access_key` | VARCHAR(64) | aksk 明文 access key（查询需要）；bearer 时为 null |
| `secret_key_encrypted` | VARCHAR(256) | aksk 的 AES-256-GCM 密文；bearer 时为 null |
| `created_at` | TIMESTAMPTZ default NOW() | |
| `last_used_at` | TIMESTAMPTZ | |
| `expires_at` | TIMESTAMPTZ | |
| `revoked_at` | TIMESTAMPTZ | |

- 索引：`ix_tokens_agent (agent_id)`、`ix_tokens_hash (token_hash) WHERE token_type = 'bearer'`（aksk 走 access_key，不进此索引）

### skills_registry — 全局 Skill Hub

| 列 | 类型 | 说明 |
|----|------|------|
| `skill_id` | VARCHAR(64) PK | |
| `name` | VARCHAR(64) NOT NULL UNIQUE | |
| `description` | TEXT default '' | |
| `version` | VARCHAR(16) default '1.0.0' | |
| `skill_source` | VARCHAR(16) | builtin / custom / organization（CHECK） |
| `storage_url` | VARCHAR(1024) NOT NULL | SKILL.md 存储 URL |
| `storage_size` | BIGINT | |
| `storage_sha256` | VARCHAR(64) | |
| `license` | VARCHAR(64) | |
| `compatibility` | VARCHAR(500) | |
| `allowed_tools` | JSONB default '[]' | |
| `enabled` | BOOLEAN default TRUE | 下架开关（已发布但临时下架） |
| `status` | VARCHAR(16) default 'pending' | **审核生命周期**（0016 加）：pending / published / rejected（CHECK）；pending/rejected 不被 worker 加载 |
| `reviewed_by` | VARCHAR(64) | 审核人（0016 加） |
| `reviewed_at` | TIMESTAMPTZ | （0016 加） |
| `reject_reason` | TEXT | （0016 加） |
| `created_by` | VARCHAR(64) | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_skills_enabled (enabled) WHERE enabled = TRUE`
- 0016 回填：`enabled=TRUE` 或 `skill_source='builtin'` 的行 → `status='published'`

### mcp_servers — 全局 MCP Hub

支持 stdio / sse / streamable_http 三种传输。

| 列 | 类型 | 说明 |
|----|------|------|
| `mcp_server_id` | VARCHAR(64) PK | |
| `name` | VARCHAR(128) NOT NULL UNIQUE | |
| `description` | TEXT default '' | |
| `transport_type` | VARCHAR(16) | stdio / sse / streamable_http（CHECK） |
| `command` | VARCHAR(256) | stdio 用 |
| `args` | JSONB default '[]' | |
| `env` | JSONB default '{}' | |
| `server_url` | VARCHAR(512) | sse/http 用 |
| `headers` | JSONB default '{}' | 加密白名单 |
| `oauth_config` | JSONB | |
| `callback_enabled` | BOOLEAN default FALSE | |
| `callback_param_name` | VARCHAR(64) | |
| `tool_search_enabled` | BOOLEAN default FALSE | |
| `enabled` | BOOLEAN default TRUE | |
| `status` | VARCHAR(16) default 'pending' | 审核生命周期（0016 加，CHECK） |
| `reviewed_by` / `reviewed_at` / `reject_reason` | | （0016 加） |
| `created_by` | VARCHAR(64) | （0016 补加，0004 原缺失） |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_mcp_enabled (enabled) WHERE enabled = TRUE`
- 0016 回填：`enabled=TRUE` → `status='published'`

### agent_skills — Agent ↔ Skill 多对多

| 列 | 类型 | 说明 |
|----|------|------|
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `skill_id` | VARCHAR(64) FK→skills_registry CASCADE | |
| `load_strategy` | VARCHAR(16) default 'on_demand' | on_demand / preload（CHECK） |
| `created_at` | TIMESTAMPTZ default NOW() | |

- 主键：`(agent_id, skill_id)`，CASCADE 双向

### agent_mcp_servers — Agent ↔ MCP 多对多

| 列 | 类型 | 说明 |
|----|------|------|
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `mcp_server_id` | VARCHAR(64) FK→mcp_servers CASCADE | |
| `override_config` | JSONB | 每 Agent 覆盖该 server 的调用配置 |
| `created_at` | TIMESTAMPTZ default NOW() | |

- 主键：`(agent_id, mcp_server_id)`，CASCADE 双向

### agent_memories — 统一上下文 + 事实记忆（pgvector）

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | BIGSERIAL PK | |
| `uid` | VARCHAR(64) NOT NULL | C 端用户 id |
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `memory_type` | VARCHAR(32) NOT NULL | 见下方枚举（CHECK，0013 放宽） |
| `fact_category` | VARCHAR(32) | 事实子类（preference/knowledge/context/behavior/goal），非 fact 时为 null（CHECK） |
| `content` | TEXT NOT NULL | |
| `content_md5` | VARCHAR(32) NOT NULL | fact 用 md5(content) 触发 UPSERT；context 子类用固定 token |
| `confidence` | FLOAT default 1.0 | |
| `embedding` | VECTOR(1536) | OpenAI text-embedding-3-small 维度；非 fact 时为 null |
| `source_thread_id` | VARCHAR(64) | |
| `access_count` | INTEGER default 0 | |
| `last_accessed_at` | TIMESTAMPTZ | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `expires_at` | TIMESTAMPTZ | |

- 约束：UNIQUE `(uid, agent_id, memory_type, content_md5)`
- **memory_type 枚举**（0013 放宽后两套并存）：
  - 6 个 context 子类型：`work_context` / `personal_context` / `top_of_mind` / `recent_months` / `earlier_context` / `long_term_background`
  - 原始集合：`preference` / `knowledge` / `context` / `behavior` / `goal` / `fact` / `identity`
- 索引：`ix_am_context (uid, agent_id, memory_type) WHERE memory_type != 'fact'`（热路径：拉取某用户的全部 context 记忆，排除走向量检索的 fact）
- HNSW 索引**未建**：低于 ~10K 行时暴力检索更快，待监控提案在 fact 行过 10K 后 `CONCURRENTLY` 添加。

### agent_quotas — Agent 配额配置（1:1）

| 列 | 类型 | 说明 |
|----|------|------|
| `agent_id` | VARCHAR(64) PK FK→agents CASCADE | 一个 Agent 一行 |
| `total_tokens_limit` | BIGINT | |
| `total_tokens_window` | VARCHAR(16) default 'month' | day / week / month（CHECK），决定 Redis key 命名 |
| `per_user_daily_limit` | INTEGER | |
| `per_user_hourly_limit` | INTEGER | |
| `rpm_limit` | INTEGER | |
| `soft_limit` | BOOLEAN default FALSE | |
| `enabled` | BOOLEAN default TRUE | |
| `updated_by` | VARCHAR(64) | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

### agent_channels — Agent IM 渠道占位（v0.2 预留）

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | BIGSERIAL PK | |
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `channel_type` | VARCHAR(32) NOT NULL | |
| `enabled` | BOOLEAN default FALSE | |
| `credential_json` | JSONB default '{}' | |
| `route_config` | JSONB default '{}' | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

- 约束：UNIQUE `(agent_id, channel_type)`
- 索引：`ix_channels_agent (agent_id)`
- v0.1 应用层不读写，仅为降低 v0.2 迁移成本而预留。

### team_models — 团队级 LLM 模型池（0008）

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | VARCHAR(64) PK | 如 `tm-<base62>`；被 `agents.model_name` 引用 |
| `team_id` | VARCHAR(64) FK→teams CASCADE | |
| `name` | VARCHAR(128) NOT NULL | 团队内可读标签 |
| `provider` | VARCHAR(32) NOT NULL | anthropic / openai / qwen ...（经 registry 解析） |
| `model_name` | VARCHAR(128) NOT NULL | 提供方模型标识，如 claude-sonnet-4-6 |
| `api_base_url` | VARCHAR(512) | 可选 base URL 覆盖（代理/Azure/Qwen 兼容端点） |
| `api_key_encrypted` | TEXT NOT NULL | API key 的 AES-256-GCM 密文（base64），明文不落盘 |
| `default_max_tokens` | INTEGER default 4096 | CHECK > 0 |
| `default_temperature` | REAL default 0.7 | CHECK 0–2 |
| `default_top_p` | REAL default 1.0 | CHECK 0–1 |
| `rate_limit_per_min` | INTEGER | 可选 RPM 上限（仅存储，由限流提案执行） |
| `max_tokens_per_day` | BIGINT | 可选日 token 上限 |
| `enabled` | BOOLEAN default TRUE | |
| `created_by` | VARCHAR(64) NOT NULL | 审计用，**无 FK** |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_team_models_team (team_id)`、`ix_team_models_team_name` UNIQUE `(team_id, name)`
- **延迟 FK**：0008 通过 `ALTER TABLE agents ADD CONSTRAINT fk_agents_model FOREIGN KEY (model_name) REFERENCES team_models(id) ON DELETE SET NULL` 补全 0004 承诺的 FK。删除模型 → Agent 的 pin 置 null（保留 Agent 行，由 owner 重新配置），`LoadModel` 返回 `model_not_found`。

---

## 5. 运行时与事件层

> 迁移：0005（建表）+ 0010（checkpoints）+ 0011（callback 去重索引）

### runs — 执行记录 + Worker 任务队列

`runs` 同时作为 Worker 任务队列：基于 Advisory Lock + `SELECT ... FOR UPDATE SKIP LOCKED` 扫描 `status='pending'` 的部分索引。

| 列 | 类型 | 说明 |
|----|------|------|
| `run_id` | VARCHAR(64) PK | |
| `thread_id` | VARCHAR(64) NOT NULL | |
| `assistant_id` | VARCHAR(64) NOT NULL | 引用 agents.agent_id，**无 FK**（审计保留） |
| `user_id` | VARCHAR(64) | B 端 |
| `uid` | VARCHAR(64) | C 端 |
| `source` | VARCHAR(32) default 'web' | web/api/feishu/dingtalk/wecom/a2a/eval/sandbox/kafka（CHECK） |
| `input` | JSONB default '{}' | |
| `output` | JSONB | |
| `metadata_json` | JSONB default '{}' | 约定键：eval/sandbox/interrupted_by/tool_call_id/token_preallocated/caller_run_id |
| `status` | VARCHAR(16) default 'pending' | pending/running/success/failed/cancelled/timeout/interrupted（CHECK）；interrupted = HITL 等待或带 checkpoint 取消 |
| `error_message` | TEXT | |
| `worker_id` | VARCHAR(128) | |
| `last_heartbeat_time` | TIMESTAMPTZ | 心跳 |
| `priority` | INTEGER default 0 | 越大越先被队列扫描 |
| `caller_agent_id` | VARCHAR(64) | A2A 调用方 |
| `caller_run_id` | VARCHAR(64) | A2A：发起本 run 的调用方 run（无 FK） |
| `a2a_session_id` | VARCHAR(64) | A2A 会话分组 |
| `a2a_wait_mode` | BOOLEAN | |
| `input_tokens` / `output_tokens` / `total_tokens` | INTEGER default 0 | |
| `duration_ms` | BIGINT default 0 | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `started_at` / `completed_at` | TIMESTAMPTZ | |

- 索引：
  - `ix_runs_fetch (priority DESC, created_at) WHERE status = 'pending'`（Worker 队列拉取热路径）
  - `ix_runs_heartbeat (last_heartbeat_time) WHERE status = 'running'`（心跳回收扫描）
  - `ix_runs_thread (thread_id, created_at DESC)`（会话历史）
  - `ix_runs_assistant (assistant_id, created_at DESC)`（按 Agent 列 run）
  - `ix_runs_caller (caller_run_id) WHERE caller_run_id IS NOT NULL`（A2A 调用方查找）
  - `ix_runs_a2a_session (a2a_session_id) WHERE a2a_session_id IS NOT NULL`
  - `ix_runs_eval ((metadata_json->>'eval')) WHERE metadata_json ? 'eval'`（表达式 + 部分索引，eval 标记过滤）
  - `ix_runs_metadata_tool_call` GIN `((metadata_json->'tool_call_id'))`（0011 加，异步回调去重）
  - `uq_runs_thread_tool_call` UNIQUE 表达式部分索引 `(thread_id, (metadata_json->>'tool_call_id')) WHERE metadata_json ? 'tool_call_id'`（0011 加，双副本并发去重，23505 → callback_already_inflight 409）

### threads_meta — 会话元数据

一个 thread 聚合一次会话上下文中的多个 run。

| 列 | 类型 | 说明 |
|----|------|------|
| `thread_id` | VARCHAR(64) PK | |
| `assistant_id` | VARCHAR(64) NOT NULL | 无 FK（同 runs 审计保留理由） |
| `user_id` / `uid` | VARCHAR(64) | |
| `thread_type` | VARCHAR(32) default 'user' | user/a2a_session/channel/eval/sandbox（CHECK） |
| `parent_agent_id` | VARCHAR(64) | |
| `title` | VARCHAR(256) | |
| `metadata_json` | JSONB default '{}' | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `last_run_at` | TIMESTAMPTZ | |

- 索引：
  - `ix_threads_assistant (assistant_id, last_run_at DESC)`
  - `ix_threads_user (user_id, last_run_at DESC) WHERE user_id IS NOT NULL`
  - `ix_threads_uid (uid, last_run_at DESC) WHERE uid IS NOT NULL`
  - `ix_threads_type (thread_type) WHERE thread_type != 'user'`（非用户 thread 是报表少数）

### run_events — 事件审计 + 历史回放

实时事件经 Redis Stream 流转；Worker 在 run 完成时把 Stream 落盘到 `run_events`，再裁剪 Stream key。

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | BIGSERIAL PK | |
| `run_id` | VARCHAR(64) NOT NULL | **无 FK**（保留策略独立，可能比 runs 活得久） |
| `thread_id` | VARCHAR(64) NOT NULL | |
| `event_type` | VARCHAR(32) NOT NULL | token/thinking/tool_call/tool_result/error/end/interrupt/resume/quota_warn（CHECK） |
| `payload` | JSONB default '{}' | |
| `seq` | BIGINT NOT NULL | 每 run 单调递增；(run_id, seq) 即回放顺序 |
| `created_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_run_events_run (run_id, seq)`、`ix_run_events_thread (thread_id, created_at DESC)`

### feedback — 用户反馈

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | BIGSERIAL PK | |
| `run_id` | VARCHAR(64) NOT NULL | 无 FK |
| `thread_id` | VARCHAR(64) NOT NULL | |
| `assistant_id` | VARCHAR(64) NOT NULL | |
| `rating` | SMALLINT | 1–5；null 表示仅留言（CHECK） |
| `comment` | TEXT | |
| `tags` | JSONB default '[]' | |
| `user_id` / `uid` | VARCHAR(64) | |
| `created_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_feedback_run (run_id)`、`ix_feedback_assistant (assistant_id, created_at DESC)`

### run_approvals — HITL 工具调用审批

一个待审批记录会让 run 停在 `interrupted` 状态；解决（approve/reject/modify）后 Worker 恢复或失败该 run。

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | BIGSERIAL PK | |
| `run_id` | VARCHAR(64) NOT NULL | 无 FK |
| `thread_id` | VARCHAR(64) NOT NULL | |
| `tool_name` | VARCHAR(128) NOT NULL | |
| `tool_input` | JSONB NOT NULL | |
| `status` | VARCHAR(16) default 'pending' | pending/approved/rejected/modified（CHECK） |
| `approver_uid` | VARCHAR(64) | |
| `approver_source` | VARCHAR(32) | |
| `modified_input` | JSONB | 仅 status=modified 时填（审批前编辑工具入参） |
| `comment` | TEXT | |
| `requested_at` | TIMESTAMPTZ default NOW() | |
| `resolved_at` | TIMESTAMPTZ | |
| `agent_id` | VARCHAR(64) NOT NULL | |

- 索引：
  - `ix_approvals_run (run_id)`
  - `ix_approvals_agent (agent_id, requested_at DESC)`
  - `ix_approvals_uid (approver_uid, requested_at DESC)`
  - `ix_approvals_pending (status) WHERE status = 'pending'`（HITL 轮询待审批）

### thread_data — 会话工作区文件清单

实际文件字节存 PV / 对象存储；此表只跟踪清单，供 UI 列出与清理。

| 列 | 类型 | 说明 |
|----|------|------|
| `thread_id` | VARCHAR(64) PK | |
| `uid` | VARCHAR(64) NOT NULL | |
| `workspace_files` | JSONB default '[]' | |
| `uploaded_files` | JSONB default '[]' | |
| `output_files` | JSONB default '[]' | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_thread_data_uid (uid)`

### checkpoints — eino CheckPointStore 后端表（0010）

eino `adk.CheckPointStore` 接口的 PG 后端。

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | VARCHAR(128) PK | checkpoint id（pheromoneai 用 `thread_id`，经 `adk.WithCheckPointID` 传入，使 Resume(thread_id) 还原上一轮状态） |
| `data` | BYTEA NOT NULL | eino 序列化的 checkpoint blob（gob，**非 JSON**，故用 bytea 而非 jsonb） |
| `updated_at` | TIMESTAMPTZ default NOW() | |

- **无 FK** 到 runs/threads_meta：checkpoint 可能比 thread 行活得更久，生命周期由 eino 管理。
- 注：0005 的注释曾声称 checkpoint 表「由 0005 提供」，实际是 spec 笔误——0005 只建了 runs/threads_meta/run_events/feedback/run_approvals/thread_data/company_config，本表由 0010 补建。

---

## 6. 评测子系统

> 迁移：0006（建 6 张表）+ 0007（种子模板）+ 0012（eval_runs.error_message）

评测子系统为全局命名空间（`eval_*` 前缀，无 `agent` 前缀），经 `eval_scenarios.agent_id` 关联 Agent。测试用例/步骤/断言以 JSONB 嵌在 `eval_scenarios.steps_json` 与 `var_sets` 中（整体替换编辑语义，只有「按 scenario 全拉」查询路径），不单独建表。

### eval_templates — 评测模板库

| 列 | 类型 | 说明 |
|----|------|------|
| `template_id` | VARCHAR(64) PK | |
| `name` | VARCHAR(128) NOT NULL | |
| `description` | TEXT default '' | |
| `category` | VARCHAR(64) NOT NULL | |
| `source` | VARCHAR(16) default 'builtin' | builtin / user / organization（CHECK） |
| `created_by` | VARCHAR(64) | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `scenario_json` | JSONB NOT NULL | 完整 scenario 定义（steps + var_sets + eval_config）；使用时拷贝进 eval_scenarios |
| `usage_count` | INTEGER default 0 | |
| `deleted_at` | TIMESTAMPTZ | 软删除 |

- 索引：`ix_eval_templates_category (category) WHERE deleted_at IS NULL`、`ix_eval_templates_source (source, created_by) WHERE deleted_at IS NULL`
- 种子：0007 预置 builtin 模板（schema 与种子数据独立版本化）

### eval_scenarios — 绑定某 Agent 的具体场景

| 列 | 类型 | 说明 |
|----|------|------|
| `scenario_id` | VARCHAR(64) PK | |
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `name` | VARCHAR(128) NOT NULL | |
| `description` | TEXT default '' | |
| `template_id` | VARCHAR(64) | 引用 eval_templates.template_id，**无 FK**（模板可独立删除，场景已自包含快照） |
| `eval_config` | JSONB default '{}' | |
| `var_sets` | JSONB default '[]' | |
| `steps_json` | JSONB NOT NULL | 测试步骤 + 断言，整体替换编辑 |
| `created_by` | VARCHAR(64) NOT NULL | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |
| `deleted_at` | TIMESTAMPTZ | |

- 索引：`ix_eval_scenarios_agent (agent_id) WHERE deleted_at IS NULL`、`ix_eval_scenarios_created_by (created_by)`

### eval_runs — 一次评测运行

scenario + agent 配置的快照 + 聚合统计。

| 列 | 类型 | 说明 |
|----|------|------|
| `eval_run_id` | VARCHAR(64) PK | |
| `scenario_id` | VARCHAR(64) FK→eval_scenarios CASCADE | |
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `snapshot_config` | JSONB NOT NULL | run 开始时冻结的 scenario+agent 配置（评测须对所测配置可复现） |
| `status` | VARCHAR(16) default 'pending' | pending/running/completed/failed/cancelled（CHECK） |
| `total_test_cases` / `passed_test_cases` / `failed_test_cases` / `error_test_cases` | INTEGER default 0 | |
| `total_steps` / `passed_steps` / `failed_steps` | INTEGER default 0 | |
| `total_tokens` | INTEGER default 0 | |
| `total_duration_ms` | BIGINT default 0 | |
| `avg_latency_ms` | FLOAT default 0 | |
| `production_run_ids` | JSONB default '[]' | 为执行测试用例而拉起的真实（非 eval）run_id 列表 |
| `error_message` | TEXT | 终态失败原因；成功/取消时为 null（0012 加） |
| `started_at` / `completed_at` | TIMESTAMPTZ | |
| `created_by` | VARCHAR(64) NOT NULL | |
| `created_at` | TIMESTAMPTZ default NOW() | |

- 索引：`ix_eval_runs_scenario (scenario_id, created_at DESC)`、`ix_eval_runs_agent (agent_id, created_at DESC)`、`ix_eval_runs_status (status) WHERE status IN ('pending','running')`（在途队列扫描）

### eval_run_results — 每个 test case 一行

| 列 | 类型 | 说明 |
|----|------|------|
| `result_id` | VARCHAR(64) PK | |
| `eval_run_id` | VARCHAR(64) FK→eval_runs CASCADE | |
| `test_index` | INTEGER NOT NULL | |
| `input_vars` | JSONB NOT NULL | |
| `status` | VARCHAR(16) default 'pending' | pending/running/passed/failed/error（CHECK） |
| `total_steps` / `passed_steps` / `failed_steps` | INTEGER default 0 | |
| `total_tokens` | INTEGER default 0 | |
| `duration_ms` | BIGINT default 0 | |
| `thread_id` | VARCHAR(64) | 执行该 test case 的真实 run（eval thread，`eval-` 前缀） |
| `started_at` / `completed_at` | TIMESTAMPTZ | |

- 约束：UNIQUE `(eval_run_id, test_index)`
- 索引：`ix_eval_run_results_run (eval_run_id)`

### eval_step_results — 每个 step 一行

| 列 | 类型 | 说明 |
|----|------|------|
| `step_result_id` | VARCHAR(64) PK | |
| `result_id` | VARCHAR(64) FK→eval_run_results CASCADE | |
| `step_order` | INTEGER NOT NULL | |
| `step_description` | TEXT default '' | |
| `user_message` | TEXT default '' | |
| `tool_calls_json` | JSONB default '[]' | |
| `ai_output` | TEXT default '' | |
| `input_tokens` / `output_tokens` / `total_tokens` | INTEGER default 0 | |
| `latency_ms` | BIGINT default 0 | |
| `llm_judge_scores` | JSONB default '{}' | judge 维度 → 分数 |
| `assertion_results` | JSONB default '[]' | 断言结果（确定性 + LLM-judge） |
| `status` | VARCHAR(16) default 'pending' | pending/running/passed/failed/error（CHECK） |
| `error_message` | TEXT | |
| `started_at` / `completed_at` | TIMESTAMPTZ | |

- 约束：UNIQUE `(result_id, step_order)`
- 索引：`ix_eval_step_results_result (result_id)`

### eval_share_links — 免登录分享评测报告

| 列 | 类型 | 说明 |
|----|------|------|
| `share_token` | VARCHAR(64) PK | URL 安全随机；仅按 token 查询，无需额外索引 |
| `eval_run_id` | VARCHAR(64) FK→eval_runs CASCADE | |
| `created_by` | VARCHAR(64) NOT NULL | |
| `created_at` | TIMESTAMPTZ default NOW() | |
| `expires_at` | TIMESTAMPTZ NOT NULL | 必填 |
| `access_count` | INTEGER default 0 | |
| `last_accessed_at` | TIMESTAMPTZ | |
| `require_password` | BOOLEAN default FALSE | |
| `password_hash` | VARCHAR(128) | bcrypt 哈希；require_password=FALSE 时为 null |

- 索引：`ix_eval_share_expires (expires_at)`、`ix_eval_share_run (eval_run_id)`

---

## 7. 配置与渠道占位

> 迁移：0005（company_config）+ 0006（platform_channels / channel_routes）

### company_config — 实例级运行时配置

key/value，JSONB 值保持类型灵活、避免 schema 抖动。

| 列 | 类型 | 说明 |
|----|------|------|
| `config_key` | VARCHAR(128) PK | |
| `config_value` | JSONB NOT NULL | |
| `description` | TEXT default '' | |
| `updated_at` | TIMESTAMPTZ default NOW() | |
| `updated_by` | VARCHAR(64) | |

- 种子键（0005）：`default_model`（null，待 team_models 落地后回填）、`max_concurrent_subagents`（3）、`memory_retention_days`（90）、`session_idle_timeout_hours`（24）、`agent_delete_retention_days`（30）

### platform_channels — 平台 IM 渠道凭证占位（v0.2 预留）

| 列 | 类型 | 说明 |
|----|------|------|
| `channel_type` | VARCHAR(32) PK | |
| `credential_json` | JSONB NOT NULL | v0.2 存 AES-256-GCM 加密的 IM 凭证 |
| `enabled` | BOOLEAN default TRUE | |
| `created_at` / `updated_at` | TIMESTAMPTZ default NOW() | |

- v0.1 应用层不读写，仅为降低 v0.2 迁移成本而预留。

### channel_routes — 每 Agent 渠道路由（v0.2 预留）

| 列 | 类型 | 说明 |
|----|------|------|
| `id` | BIGSERIAL PK | |
| `agent_id` | VARCHAR(64) FK→agents CASCADE | |
| `channel_type` | VARCHAR(32) FK→platform_channels | |
| `route_key` | VARCHAR(256) NOT NULL | |
| `route_config` | JSONB default '{}' | |
| `is_default` | BOOLEAN default FALSE | |
| `created_at` | TIMESTAMPTZ default NOW() | |

- 约束：UNIQUE `(channel_type, route_key)`（每渠道每 key 一条路由）
- 索引：`ix_routes_agent (agent_id)`
- v0.1 应用层不读写。

---

## 8. 迁移历史

| 迁移 | 标题 | 关键变更 |
|------|------|----------|
| 0001 | init | 启用 `vector` + `uuid-ossp` 扩展 |
| 0002 | identity_and_org | users / user_identities / user_mappings / teams / team_members / agent_members（agent_id FK 延迟） |
| 0003 | seed_platform_admin | 预置 `u_admin` 平台管理员 |
| 0004 | agents | agents / agent_api_tokens / skills_registry / mcp_servers / agent_skills / agent_mcp_servers / agent_memories / agent_quotas / agent_channels + 补 agent_members.agent_id FK（model_name FK 延迟） |
| 0005 | runs_and_runtime | runs / threads_meta / run_events / feedback / run_approvals / thread_data / company_config + 种子配置 |
| 0006 | eval_and_channels | eval_templates / eval_scenarios / eval_runs / eval_run_results / eval_step_results / eval_share_links / platform_channels / channel_routes |
| 0007 | seed_eval_templates | 预置 builtin 评测模板 |
| 0008 | team_models | team_models + 补 agents.model_name FK（SET NULL） |
| 0009 | agents_tool_groups_nullable | agents.tool_groups 允许 NULL（三态） |
| 0010 | checkpoints | eino CheckPointStore 后端表（bytea blob） |
| 0011 | runs_callback_index | 异步回调去重索引（GIN + 部分唯一表达式索引） |
| 0012 | eval_runs_error_message | eval_runs 加 error_message |
| 0013 | memory_context_types | 放宽 agent_memories.memory_type CHECK，接受 6 个 context 子类型 |
| 0014 | team_name_unique | teams.name 活跃唯一部分索引 |
| 0015 | users_password_hash | users 加 username + password_hash（密码登录） |
| 0016 | hub_review_and_user_ban | skills/mcp 加审核生命周期列 + users 加封禁/软删列 |

---

## 9. 索引一览

### 9.1 部分索引（WHERE 过滤，针对热路径）

| 表 | 索引 | 用途 |
|----|------|------|
| agents | `ix_agents_status WHERE status='published'` | 列已发布 Agent |
| agents | `ix_agents_visibility WHERE status='published' AND visibility='public'` | 平台目录 |
| agents | `ix_agents_team_name UNIQUE WHERE deleted_at IS NULL` | 软删后名称复用 |
| teams | `ix_teams_name UNIQUE WHERE deleted_at IS NULL` | 全局名称唯一（活跃） |
| users | `ix_users_username UNIQUE WHERE username IS NOT NULL` | 允许多 null |
| agent_api_tokens | `ix_tokens_hash WHERE token_type='bearer'` | 仅索引 Bearer |
| skills_registry | `ix_skills_enabled WHERE enabled=TRUE` | 能力加载 |
| mcp_servers | `ix_mcp_enabled WHERE enabled=TRUE` | |
| agent_memories | `ix_am_context WHERE memory_type!='fact'` | context 拉取，排除向量检索的 fact |
| runs | `ix_runs_fetch WHERE status='pending'` | Worker 队列扫描 |
| runs | `ix_runs_heartbeat WHERE status='running'` | 心跳回收 |
| runs | `ix_runs_caller WHERE caller_run_id IS NOT NULL` | A2A |
| runs | `ix_runs_a2a_session WHERE a2a_session_id IS NOT NULL` | A2A |
| runs | `ix_runs_eval WHERE metadata_json ? 'eval'` | eval 标记过滤（表达式） |
| runs | `uq_runs_thread_tool_call UNIQUE WHERE metadata_json ? 'tool_call_id'` | 回调并发去重（表达式） |
| threads_meta | `ix_threads_user WHERE user_id IS NOT NULL` | |
| threads_meta | `ix_threads_uid WHERE uid IS NOT NULL` | |
| threads_meta | `ix_threads_type WHERE thread_type!='user'` | 报表少数路径 |
| run_approvals | `ix_approvals_pending WHERE status='pending'` | HITL 轮询 |
| eval_templates | `ix_eval_templates_category WHERE deleted_at IS NULL` | |
| eval_scenarios | `ix_eval_scenarios_agent WHERE deleted_at IS NULL` | |
| eval_runs | `ix_eval_runs_status WHERE status IN ('pending','running')` | 在途队列 |

### 9.2 GIN 索引

| 表 | 索引 | 用途 |
|----|------|------|
| runs | `ix_runs_metadata_tool_call GIN ((metadata_json->'tool_call_id'))` | JSONB `->`/`?` 查找 |

### 9.3 唯一约束/索引

| 表 | 唯一键 |
|----|--------|
| user_identities | `(provider, subject)` |
| user_mappings | `(source, source_user_id)`、`(uid, source)` |
| team_members | `(team_id, user_id)` PK |
| agent_members | `(agent_id, user_id)` PK |
| agents | `ix_agents_team_name (team_id, name) WHERE deleted_at IS NULL` |
| teams | `ix_teams_name (name) WHERE deleted_at IS NULL` |
| users | `ix_users_username (username) WHERE username IS NOT NULL` |
| skills_registry | `name` |
| mcp_servers | `name` |
| agent_skills | `(agent_id, skill_id)` PK |
| agent_mcp_servers | `(agent_id, mcp_server_id)` PK |
| agent_memories | `(uid, agent_id, memory_type, content_md5)` |
| agent_quotas | `agent_id` PK（1:1） |
| agent_channels | `(agent_id, channel_type)` |
| team_models | `ix_team_models_team_name (team_id, name)` |
| eval_run_results | `(eval_run_id, test_index)` |
| eval_step_results | `(result_id, step_order)` |
| channel_routes | `(channel_type, route_key)` |

### 9.4 待建索引

- `agent_memories` 的 **HNSW 向量索引**：当前未建（< ~10K fact 行时暴力检索更快），待 fact 行过 10K 后由监控提案 `CONCURRENTLY` 添加。
