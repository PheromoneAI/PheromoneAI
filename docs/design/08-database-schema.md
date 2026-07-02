# D8. 数据库表结构

> 版本：v0.1.0-draft  
> 日期：2026-06-22  
> 状态：设计阶段

## 8.1 文件→数据库迁移全景

| 原存储位置 | 存储内容 | pheromoneai 表 | 迁移原因 |
|------------|---------|-------|---------|
| `.eino/agents/{name}/SOUL.md` | Agent 人格定义 | `agents.soul` | 多 Agent 管理、版本控制、在线编辑 |
| `.eino/agents/{name}/config.yaml` | Agent 配置 | `agents` 表各字段 | 动态配置、API 管理、渠道绑定 |
| `eino/config.yaml` | 全局配置 | 保留文件 | 基础设施级（模型列表、DB连接）仍用文件 |
| `eino/extensions_config.json` | MCP + Skills | `skills_registry` + `mcp_servers` | 多 Agent 独立配置、动态热加载 |
| `eino/skills/{name}/SKILL.md` | Skill 内容 | `skills_registry`(元数据) + S3/MinIO(ZIP) | 跨 Worker 共享、版本管理 |
| `users/{uid}/agents/{name}/memory.json` | Agent 记忆 | `agent_memories` | 结构化存储、向量检索、增量更新 |
| `users/{uid}/threads/{tid}/` | 工作区/上传/输出 | `thread_data`(元数据) + PV(内容) | 元数据进表查询，大文件保持 PV |
| Agent API tokens | 无 (无) | `agent_api_tokens` | AK/SK + Bearer Token |
| Agent IM 绑定 | 无 (全局) | `agent_channels` | JSONB 通用渠道配置 |
| `.eino/data/users/{uid}/approvals.yaml` | 审批记录 | `run_approvals` | HITL 审批记录、可查询、可统计 |

## 8.2 表清单总览

```
身份与组织:
├── users                    # B 端平台用户主表（业务身份）
├── user_identities          # B 端身份绑定（多登录方式 → 同一 user_id）
├── user_mappings            # C 端跨来源身份统一（IM 渠道用户）
├── teams                    # Team 定义 (组织容器)
├── team_members             # Team 成员关系 (B端用户 ↔ Team)
├── agent_members            # Agent 成员权限 (B端用户 ↔ Agent, per-agent RBAC)

Agent 核心:
├── agents                   # Agent 定义 ★ 核心
├── agent_api_tokens         # Agent API 凭证
├── agent_mcp_servers        # Agent ↔ MCP 多对多
├── agent_skills             # Agent ↔ Skill 多对多
├── agent_memories           # Agent 记忆 (per user+agent)
├── agent_channels           # Agent IM 渠道绑定 (JSONB)
├── agent_quotas             # Agent 限流配额配置（详见 D17）

运行时（既有表，本设计扩展字段）:
├── runs                     # 执行记录（扩展 worker_id/心跳/A2A 字段）
├── threads_meta             # Thread 元数据（扩展 thread_type）
├── run_events               # 事件日志
├── feedback                 # 用户反馈
├── checkpoints              # eino 管理
├── checkpoint_writes        # eino 管理
└── store                    # eino 管理

平台/能力注册表:
├── skills_registry          # Skill 元数据注册表 (全局 Hub)
├── mcp_servers              # MCP Server 注册表 (全局 Hub)
├── thread_data              # Thread 工作区元数据
├── platform_channels        # 平台渠道凭证（v0.2 IM 渠道用）
├── channel_routes           # 渠道→Agent 路由（v0.2 IM 渠道用）
├── run_approvals            # HITL 审批记录
└── company_config           # 实例级全局配置
```

> **说明**：`users` + `user_identities` 用于 **B 端平台用户**（Web 登录管理后台），`user_mappings` 用于 **C 端终端用户**（通过 IM 渠道与 Agent 对话的人）。两者职责不同，不混用。详见 design/03-oidc-authentication.md。

---

## 8.3 核心表 DDL

### 8.3.-1 `users` + `user_identities` — B 端平台用户身份

> 业务源文档：design/03-oidc-authentication.md §3.2.2。此处保留完整 DDL 以便迁移脚本和 ORM 直接引用。

```sql
-- B 端用户主表（业务身份）
CREATE TABLE users (
    user_id           VARCHAR(64) PRIMARY KEY,         -- 统一内部标识，如 'u_xxx'
    display_name      VARCHAR(128),
    avatar_url        VARCHAR(512),
    is_platform_admin BOOLEAN DEFAULT FALSE,           -- 平台管理员标记
    created_at        TIMESTAMPTZ DEFAULT NOW(),
    last_login_at     TIMESTAMPTZ
);

-- B 端身份绑定表（支持同一 user_id 绑定多个登录方式）
CREATE TABLE user_identities (
    id           SERIAL PRIMARY KEY,
    user_id      VARCHAR(64) NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    provider     VARCHAR(32) NOT NULL,                 -- 'github' / 'phone' / 'ldap' / 'gitlab' / ...
    subject      VARCHAR(256) NOT NULL,                -- provider 内的唯一标识（如 GitHub user_id）
    display_name VARCHAR(128),                         -- 该来源的显示名
    linked_at    TIMESTAMPTZ DEFAULT NOW(),

    UNIQUE (provider, subject)
);

CREATE INDEX ix_user_identities_user ON user_identities (user_id);
```

**说明**：
- `users.user_id` 是 pheromoneai 内部稳定的用户主键，所有业务表（teams、agents、agent_members、...）外键指向它
- `user_identities` 表实现多登录方式绑定：同一 `user_id` 可以同时绑定 `(github, "zhangsan")` 和 `(phone, "13800138000")`
- OIDC 登录流程：查 `user_identities` 按 `(provider, subject)` 找 → 命中则取出 `user_id`；未命中则创建新 `users` 行 + 插入 `user_identities` 行
- 平台管理员初始化：DB 迁移脚本预置一条 `users` 记录，`is_platform_admin=TRUE`，再绑定到管理员的 GitHub 账号

### 8.3.0 `teams` + `team_members` — Team 组织容器

```sql
CREATE TABLE teams (
    team_id         VARCHAR(64) PRIMARY KEY,
    name            VARCHAR(128) NOT NULL,
    description     TEXT DEFAULT '',
    avatar          VARCHAR(512),
    created_by      VARCHAR(64) NOT NULL,               -- 创建者 user_id
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ
);

CREATE TABLE team_members (
    team_id         VARCHAR(64) NOT NULL REFERENCES teams(team_id) ON DELETE CASCADE,
    user_id         VARCHAR(64) NOT NULL REFERENCES users(user_id),
    role            VARCHAR(16) NOT NULL DEFAULT 'member',  -- 'owner' / 'admin' / 'member'
    joined_at       TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (team_id, user_id)
);

CREATE INDEX ix_team_members_user ON team_members (user_id);
```

### 8.3.0b `agent_members` — Agent 级 RBAC

Agent 级别的权限，在 Team 角色基础上叠加。

```sql
CREATE TABLE agent_members (
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    user_id         VARCHAR(64) NOT NULL REFERENCES users(user_id),
    role            VARCHAR(16) NOT NULL DEFAULT 'read',    -- 'admin' / 'write' / 'read'
    added_by        VARCHAR(64),
    added_at        TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (agent_id, user_id)
);

CREATE INDEX ix_agent_members_user ON agent_members (user_id);
```

### 8.3.1 `agents` — Agent 定义 ★

**替代**: `SOUL.md` + `config.yaml`（文件系统）

```sql
CREATE TABLE agents (
    agent_id        VARCHAR(64) PRIMARY KEY,
    name            VARCHAR(128) NOT NULL,
    description     TEXT DEFAULT '',
    soul            TEXT DEFAULT '',                  -- SOUL.md 全文
    avatar          VARCHAR(512),
    model_name      VARCHAR(128),                     -- null = 继承全局默认

    -- 能力
    tool_groups     JSONB DEFAULT NULL,               -- null=全部, ["web"], [] = none
    thinking_enabled BOOLEAN DEFAULT TRUE,
    reasoning_effort VARCHAR(10) DEFAULT 'medium',

    -- 生命周期
    status          VARCHAR(16) DEFAULT 'draft',      -- draft/published/disabled

    -- 归属
    team_id         VARCHAR(64) NOT NULL REFERENCES teams(team_id),  -- 所属 Team（必填）
    visibility      VARCHAR(16) DEFAULT 'private',    -- 'private' / 'public'

    -- 子代理
    subagent_enabled BOOLEAN DEFAULT TRUE,
    max_concurrent_subagents INTEGER DEFAULT 3,

    -- 扩展
    extra_config    JSONB DEFAULT '{}',

    -- 审计
    created_by      VARCHAR(64) NOT NULL,             -- 创建者 user_id（审计字段，非所有权）
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ
);

CREATE INDEX ix_agents_status ON agents (status) WHERE status = 'published';
CREATE INDEX ix_agents_team ON agents (team_id);
CREATE INDEX ix_agents_visibility ON agents (visibility) WHERE status = 'published' AND visibility = 'public';
```

### 8.3.2 `agent_api_tokens` — Agent 对外 API 凭证

```sql
CREATE TABLE agent_api_tokens (
    id              VARCHAR(64) PRIMARY KEY,
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,

    token_type      VARCHAR(16) NOT NULL,              -- 'bearer' / 'aksk'
    token_name      VARCHAR(128),                      -- "生产环境"
    token_prefix    VARCHAR(16),
    token_hash      VARCHAR(128),                      -- SHA-256(完整token)
    scopes          JSONB DEFAULT '["runs:create","runs:read"]',

    -- AK/SK 专有
    access_key      VARCHAR(64),
    secret_key_encrypted VARCHAR(256),                 -- AES-256-GCM(SK)

    created_at      TIMESTAMPTZ DEFAULT NOW(),
    last_used_at    TIMESTAMPTZ,
    expires_at      TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ
);

CREATE INDEX ix_tokens_agent ON agent_api_tokens (agent_id);
CREATE INDEX ix_tokens_hash ON agent_api_tokens (token_hash) WHERE token_type = 'bearer';
```

### 8.3.3 `agent_mcp_servers` — Agent ↔ MCP 多对多

```sql
CREATE TABLE agent_mcp_servers (
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    mcp_server_id   VARCHAR(64) NOT NULL REFERENCES mcp_servers(mcp_server_id) ON DELETE CASCADE,
    override_config JSONB DEFAULT NULL,                -- 按 Agent 覆盖 MCP 参数
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (agent_id, mcp_server_id)
);
```

### 8.3.4 `agent_skills` — Agent ↔ Skill 多对多

```sql
CREATE TABLE agent_skills (
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    skill_id        VARCHAR(64) NOT NULL REFERENCES skills_registry(skill_id) ON DELETE CASCADE,
    load_strategy   VARCHAR(16) DEFAULT 'on_demand',   -- 'on_demand' / 'preload'
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    PRIMARY KEY (agent_id, skill_id)
);
```

### 8.3.5 `agent_memories` — Agent 记忆

**替代**: `users/{uid}/agents/{name}/memory.json`

**设计**: 和 eino 现有记忆结构对齐——Context 字段全量加载，Facts 向量混合检索。

```sql
CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE agent_memories (
    id              BIGSERIAL PRIMARY KEY,
    uid             VARCHAR(64) NOT NULL,               -- C端统一用户标识
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,

    -- eino 记忆分类
    memory_type     VARCHAR(32) NOT NULL,
    -- 'work_context'          — 工作场景 (2-3句)
    -- 'personal_context'     — 个人偏好 (1-2句)
    -- 'top_of_mind'          — 当前关注点 (3-5句，更新最频繁)
    -- 'recent_months'        — 近几个月 (4-6句)
    -- 'earlier_context'      — 早期背景 (3-5句)
    -- 'long_term_background' — 长期背景 (2-4句，几乎不变)
    -- 'fact'                 — 离散事实

    -- fact 子分类 (仅 memory_type='fact' 时使用)
    fact_category   VARCHAR(32),
    -- 'preference' / 'knowledge' / 'context' / 'behavior' / 'goal'

    -- 内容
    content         TEXT NOT NULL,
    content_md5     VARCHAR(32) NOT NULL,               -- fact 去重键; context 字段填 "context"
    confidence      FLOAT DEFAULT 1.0,

    -- 向量 (仅 fact 需要语义检索，context 字段为 NULL)
    embedding       VECTOR(1536),

    -- 来源
    source_thread_id VARCHAR(64),

    -- 检索统计 (仅 fact)
    access_count    INTEGER DEFAULT 0,
    last_accessed_at TIMESTAMPTZ,

    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW(),
    expires_at      TIMESTAMPTZ,

    UNIQUE (uid, agent_id, memory_type, content_md5)
);

-- Context 全量加载
CREATE INDEX ix_am_context ON agent_memories (uid, agent_id, memory_type)
    WHERE memory_type != 'fact';

-- Fact 向量索引 (数据量达标后建)
-- CREATE INDEX ix_am_embedding ON agent_memories USING hnsw (embedding vector_cosine_ops)
--     WHERE memory_type = 'fact';
```

### 8.3.6 `agent_channels` — Agent IM 渠道绑定

**设计**: JSONB 存储渠道凭证，新增渠道类型（Discord/Slack/...）只需 INSERT，不改表结构。

```sql
CREATE TABLE agent_channels (
    id              BIGSERIAL PRIMARY KEY,
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,

    channel_type    VARCHAR(32) NOT NULL,
    -- 'feishu' | 'wechat' | 'wecom' | 'dingtalk' | 'slack' | 'telegram' | 'kafka' | ...

    enabled         BOOLEAN DEFAULT FALSE,

    -- 渠道凭证 (AES-256-GCM 加密存储)
    credential_json JSONB NOT NULL DEFAULT '{}',
    -- feishu:  {"app_id":"xxx", "app_secret_encrypted":"xxx"}
    -- wechat:  {"bot_token_encrypted":"xxx"}
    -- kafka:   {"bootstrap_servers":"...", "sasl_username":"...", "sasl_password_encrypted":"..."}

    -- 路由规则
    route_config    JSONB NOT NULL DEFAULT '{}',
    -- {"type":"group", "group_id":"oc_xxx"}
    -- {"type":"keyword", "keywords":["/改写","/翻译"]}
    -- {"type":"kafka_topic", "topic":"content-rewrite"}

    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW(),

    UNIQUE (agent_id, channel_type)
);

CREATE INDEX ix_channels_agent ON agent_channels (agent_id);
```

### 8.3.7 `platform_channels` + `channel_routes` — 平台渠道凭证 + 路由

渠道的**平台级凭证**和**路由规则**分开，Agent 只关联路由。

```sql
-- 平台渠道凭证 (平台管理员配置，所有 Agent 共享)
CREATE TABLE platform_channels (
    channel_type    VARCHAR(32) PRIMARY KEY,            -- 'feishu' | 'wechat' | ...
    credential_json JSONB NOT NULL,                     -- 平台级凭证 (AES-256-GCM)
    enabled         BOOLEAN DEFAULT TRUE,
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

-- 渠道路由 (Agent 创建者或管理员配置)
CREATE TABLE channel_routes (
    id              BIGSERIAL PRIMARY KEY,
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    channel_type    VARCHAR(32) NOT NULL REFERENCES platform_channels(channel_type),
    route_key       VARCHAR(256) NOT NULL,              -- 群ID / Kafka topic / 微信号
    route_config    JSONB DEFAULT '{}',                 -- 额外路由参数
    is_default      BOOLEAN DEFAULT FALSE,               -- 兜底路由
    created_at      TIMESTAMPTZ DEFAULT NOW(),

    UNIQUE (channel_type, route_key)
);

CREATE INDEX ix_routes_agent ON channel_routes (agent_id);
```

### 8.3.8 `user_mappings` — C端用户跨来源身份统一

> 与 `user_identities` 的区别：本表服务 **C 端终端用户**（IM 渠道里和 Agent 对话的人，如飞书群里的同事）；`user_identities` 服务 **B 端平台用户**（登录 pheromoneai 后台管理 Agent 的运营/开发人员）。两者不互通，下游业务（记忆、threads、审批）认 `uid`，认证 JWT 认 `user_id`。

```sql
CREATE TABLE user_mappings (
    id              SERIAL PRIMARY KEY,
    uid             VARCHAR(64) NOT NULL,               -- C 端统一内部用户标识
    source          VARCHAR(32) NOT NULL,               -- 'web' / 'feishu' / 'wechat' / 'dingtalk' / 'kafka'
    source_user_id  VARCHAR(256) NOT NULL,              -- 来源系统中的原始 ID
    display_name    VARCHAR(128),
    linked_at       TIMESTAMPTZ DEFAULT NOW(),
    linked_by       VARCHAR(64),                        -- 'user' / 'admin' / 'auto'
    metadata        JSONB DEFAULT '{}',

    UNIQUE (source, source_user_id),
    UNIQUE (uid, source)
);

CREATE INDEX ix_mappings_uid ON user_mappings (uid);
```

### 8.3.9 `run_approvals` — HITL 审批记录

**替代**: `.eino/data/users/{uid}/approvals.yaml`

审批**规则**由 Agent 的 `interrupt_on` 配置管理（不需要表），审批**记录**存在此表中。

```sql
CREATE TABLE run_approvals (
    id              BIGSERIAL PRIMARY KEY,
    run_id          VARCHAR(64) NOT NULL,              -- 哪个 run
    thread_id       VARCHAR(64) NOT NULL,

    -- 中断信息
    tool_name       VARCHAR(128) NOT NULL,             -- 被拦截的工具名
    tool_input      JSONB NOT NULL,                    -- 审批前的原始参数

    -- 审批状态
    status          VARCHAR(16) NOT NULL DEFAULT 'pending',
    -- 'pending'  = 等待审批 / 'approved' = 通过 / 'rejected' = 拒绝 / 'modified' = 修改后通过

    -- 审批人 (C端用户)
    approver_uid    VARCHAR(64),
    approver_source VARCHAR(32),                        -- 'web' / 'feishu' / ...

    -- 审批结果
    modified_input  JSONB,                              -- 修改后的参数 (仅 modified)
    comment         TEXT,                               -- 审批意见

    requested_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at     TIMESTAMPTZ,

    agent_id        VARCHAR(64) NOT NULL               -- 哪个 Agent 触发的
);

CREATE INDEX ix_approvals_run ON run_approvals (run_id);
CREATE INDEX ix_approvals_agent ON run_approvals (agent_id, requested_at DESC);
CREATE INDEX ix_approvals_uid ON run_approvals (approver_uid, requested_at DESC);
CREATE INDEX ix_approvals_pending ON run_approvals (status) WHERE status = 'pending';
```

### 8.3.10 `skills_registry` — Skill 元数据注册表 (全局 Hub)

**内容存储**: Skill ZIP 包在 **S3/MinIO**，表中存元数据。

```sql
CREATE TABLE skills_registry (
    skill_id        VARCHAR(64) PRIMARY KEY,
    name            VARCHAR(64) NOT NULL UNIQUE,
    description     TEXT DEFAULT '',
    version         VARCHAR(16) DEFAULT '1.0.0',

    skill_source    VARCHAR(16) NOT NULL,                -- 'builtin' / 'custom' / 'organization'

    -- S3/MinIO 位置
    storage_url     VARCHAR(1024) NOT NULL,              -- "s3://skills-bucket/skills/custom/content-style.zip"
    storage_size    BIGINT,
    storage_sha256  VARCHAR(64),

    license         VARCHAR(64),
    compatibility   VARCHAR(500),
    allowed_tools   JSONB DEFAULT '[]',

    enabled         BOOLEAN DEFAULT TRUE,
    created_by      VARCHAR(64),
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_skills_enabled ON skills_registry (enabled) WHERE enabled = TRUE;
```

### 8.3.11 `mcp_servers` — MCP Server 注册表 (全局 Hub)

```sql
CREATE TABLE mcp_servers (
    mcp_server_id   VARCHAR(64) PRIMARY KEY,
    name            VARCHAR(128) NOT NULL UNIQUE,
    description     TEXT DEFAULT '',

    transport_type  VARCHAR(16) NOT NULL,                -- 'stdio' / 'sse' / 'streamable_http'

    -- stdio
    command         VARCHAR(256),
    args            JSONB DEFAULT '[]',
    env             JSONB DEFAULT '{}',

    -- SSE/HTTP
    server_url      VARCHAR(512),
    headers         JSONB DEFAULT '{}',
    oauth_config    JSONB DEFAULT NULL,

    -- 异步回调 (pheromoneai 特有)
    callback_enabled BOOLEAN DEFAULT FALSE,
    callback_param_name VARCHAR(64),

    -- 工具延迟加载
    tool_search_enabled BOOLEAN DEFAULT FALSE,

    enabled         BOOLEAN DEFAULT TRUE,
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_mcp_enabled ON mcp_servers (enabled) WHERE enabled = TRUE;
```

### 8.3.12 `thread_data` — Thread 工作区元数据

**内容在 PV 本地盘**，表中只存文件列表元数据。

```sql
CREATE TABLE thread_data (
    thread_id       VARCHAR(64) NOT NULL PRIMARY KEY,
    uid             VARCHAR(64) NOT NULL,

    workspace_files JSONB DEFAULT '[]',     -- [{path, size, mime_type, created_at}]
    uploaded_files  JSONB DEFAULT '[]',     -- [{path, original_name, size, mime_type, converted}]
    output_files    JSONB DEFAULT '[]',     -- [{path, size, mime_type, created_at, presented}]

    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_thread_data_uid ON thread_data (uid);
```

### 8.3.13 `company_config` — 实例级全局配置

```sql
CREATE TABLE company_config (
    config_key      VARCHAR(128) PRIMARY KEY,
    config_value    JSONB NOT NULL,
    description     TEXT DEFAULT '',
    updated_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_by      VARCHAR(64)
);

-- 预置配置项
INSERT INTO company_config VALUES
    ('default_model', '{"name":"claude-sonnet-4-6","provider":"anthropic"}', '平台默认模型'),
    ('max_concurrent_subagents', '3', '每个 Agent 最大并发子代理数'),
    ('memory_retention_days', '90', '记忆保留天数'),
    ('session_idle_timeout_hours', '24', 'A2A Session 空闲超时');
```

---

## 8.4 运行时表完整 DDL（runs / threads_meta / run_events / feedback）

> 这些表在 hermes-agent 中已存在；本节给出 pheromoneai v0.1 的**完整目标态 DDL**（含 hermes-agent 已有字段 + pheromoneai 新增字段）。新部署直接用 §8.4.x 的 CREATE TABLE 即可；从 hermes-agent 迁移时使用 §8.4.5 的 ALTER 脚本增量补字段。

### 8.4.1 `runs` 表

```sql
CREATE TABLE runs (
    -- 主键与归属
    run_id              VARCHAR(64) PRIMARY KEY,           -- 'run-xxx'
    thread_id           VARCHAR(64) NOT NULL,              -- 关联 threads_meta
    assistant_id        VARCHAR(64) NOT NULL,              -- 目标 Agent（agents.agent_id）

    -- 调用方身份
    user_id             VARCHAR(64),                       -- B 端调用者 user_id（Web 调用时）
    uid                 VARCHAR(64),                       -- C 端终端用户 uid（IM 渠道调用时）
    source              VARCHAR(32) NOT NULL DEFAULT 'web',-- 'web' / 'api' / 'feishu' / 'a2a' / 'eval'

    -- 输入/输出
    input               JSONB NOT NULL DEFAULT '{}',       -- 输入消息（schema.Message 数组）
    output              JSONB DEFAULT NULL,                -- 最终输出消息（执行完成后填充）
    metadata_json       JSONB NOT NULL DEFAULT '{}',       -- 元数据（含 "eval": true 等标记）

    -- 生命周期
    status              VARCHAR(16) NOT NULL DEFAULT 'pending',
    -- 'pending' → 'running' → 'success' / 'failed' / 'cancelled' / 'timeout'
    error_message       TEXT,                              -- failed 时的错误信息

    -- Worker 调度
    worker_id           VARCHAR(128),                      -- 抢到任务的 Worker Pod 标识
    last_heartbeat_time TIMESTAMPTZ,                       -- Worker 心跳时间（用于超时检测）
    priority            INTEGER DEFAULT 0,                 -- 调度优先级，数字越大越优先

    -- A2A 调用链
    caller_agent_id     VARCHAR(64),                       -- 调用方 Agent（仅 A2A）
    caller_run_id       VARCHAR(64),                       -- 调用方的 run_id（用于回溯）
    a2a_session_id      VARCHAR(64),                       -- A2A 会话 ID（多轮上下文）
    a2a_wait_mode       BOOLEAN,                           -- true=同步等待, false=异步回调

    -- 计量
    input_tokens        INTEGER DEFAULT 0,
    output_tokens       INTEGER DEFAULT 0,
    total_tokens        INTEGER DEFAULT 0,
    duration_ms         BIGINT DEFAULT 0,                  -- 实际执行耗时（毫秒）

    -- 时间戳
    created_at          TIMESTAMPTZ DEFAULT NOW(),
    updated_at          TIMESTAMPTZ DEFAULT NOW(),
    started_at          TIMESTAMPTZ,                       -- 进入 running 的时间
    completed_at        TIMESTAMPTZ                        -- 进入终态的时间
);

-- 索引
-- 抢任务：按状态+优先级筛选，部分索引节省空间
CREATE INDEX ix_runs_fetch ON runs (priority DESC, created_at)
    WHERE status = 'pending';

-- 心跳超时巡检（CronJob 用）
CREATE INDEX ix_runs_heartbeat ON runs (last_heartbeat_time)
    WHERE status = 'running';

-- 线程内查询（前端拉历史、Worker 防并发）
CREATE INDEX ix_runs_thread ON runs (thread_id, created_at DESC);

-- Agent 调用统计 / 日志页
CREATE INDEX ix_runs_assistant ON runs (assistant_id, created_at DESC);

-- A2A 调用链溯源
CREATE INDEX ix_runs_caller ON runs (caller_run_id) WHERE caller_run_id IS NOT NULL;
CREATE INDEX ix_runs_a2a_session ON runs (a2a_session_id) WHERE a2a_session_id IS NOT NULL;

-- 评估 run 过滤
CREATE INDEX ix_runs_eval ON runs ((metadata_json->>'eval')) WHERE metadata_json ? 'eval';
```

**字段说明**：
- `user_id` vs `uid`：B 端 `user_id` 来自 JWT（authentication 经过的运营/开发人员）；C 端 `uid` 来自 IM 渠道映射（飞书群里和 Agent 对话的人）。同一 run 通常只有一个有值
- `metadata_json`：自由扩展字段，已知用法：`"eval": true` 标记评估产生的 run、`"channel": "feishu"` 标记 IM 源、`"interrupted_by": "approval"` 标记 HITL 中断
- `a2a_wait_mode = true`：调用方 Agent 同步等结果；`false`：调用方 Agent 立即返回，被调方完成后通过 external_event 回调
- `status='timeout'`：CronJob 巡检发现 `last_heartbeat_time` 超过阈值（默认 60s）触发，详见 design/13-deployment.md

### 8.4.2 `threads_meta` 表

```sql
CREATE TABLE threads_meta (
    thread_id        VARCHAR(64) PRIMARY KEY,           -- 'th-xxx' / 'eval-{agentID}-...'
    assistant_id     VARCHAR(64) NOT NULL,              -- 主 Agent

    -- 归属
    user_id          VARCHAR(64),                       -- B 端创建者
    uid              VARCHAR(64),                       -- C 端关联用户

    -- 类型
    thread_type      VARCHAR(32) NOT NULL DEFAULT 'user',
    -- 'user' = 用户对话, 'a2a_session' = Agent间协作, 'channel' = IM 渠道, 'eval' = 评估
    parent_agent_id  VARCHAR(64),                       -- A2A 场景下记录调用链来源

    -- 业务字段
    title            VARCHAR(256),                      -- 自动生成的会话标题
    metadata_json    JSONB DEFAULT '{}',

    created_at       TIMESTAMPTZ DEFAULT NOW(),
    updated_at       TIMESTAMPTZ DEFAULT NOW(),
    last_run_at      TIMESTAMPTZ                         -- 最后一次有 run 的时间（用于排序）
);

CREATE INDEX ix_threads_assistant ON threads_meta (assistant_id, last_run_at DESC);
CREATE INDEX ix_threads_user ON threads_meta (user_id, last_run_at DESC) WHERE user_id IS NOT NULL;
CREATE INDEX ix_threads_uid ON threads_meta (uid, last_run_at DESC) WHERE uid IS NOT NULL;
CREATE INDEX ix_threads_type ON threads_meta (thread_type) WHERE thread_type != 'user';
```

### 8.4.3 `run_events` 表

```sql
CREATE TABLE run_events (
    id              BIGSERIAL PRIMARY KEY,
    run_id          VARCHAR(64) NOT NULL,                -- 关联 runs.run_id（不加 FK 以避免删 run 时连锁）
    thread_id       VARCHAR(64) NOT NULL,

    event_type      VARCHAR(32) NOT NULL,
    -- 'token' / 'thinking' / 'tool_call' / 'tool_result' / 'error' / 'end' / 'interrupt' / 'resume'

    payload         JSONB NOT NULL DEFAULT '{}',         -- 事件载荷
    seq             BIGINT NOT NULL,                     -- run 内单调递增序号（Redis Stream 重放用）

    created_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_run_events_run ON run_events (run_id, seq);
CREATE INDEX ix_run_events_thread ON run_events (thread_id, created_at DESC);
```

> `run_events` 表用于**审计与历史回看**；实时事件流通过 Redis Stream 推送（详见 design/06-redis-streambridge.md）。run 完成时 Worker 把 Redis Stream 的事件落到此表，再清理 Stream。

### 8.4.4 `feedback` 表

```sql
CREATE TABLE feedback (
    id              BIGSERIAL PRIMARY KEY,
    run_id          VARCHAR(64) NOT NULL,                -- 用户评价的 run
    thread_id       VARCHAR(64) NOT NULL,
    assistant_id    VARCHAR(64) NOT NULL,

    -- 反馈内容
    rating          SMALLINT,                            -- 1-5 星，或 -1/0/1（差/无/好）
    comment         TEXT,
    tags            JSONB DEFAULT '[]',                  -- ["幻觉","回答慢","风格不符",...]

    -- 反馈人
    user_id         VARCHAR(64),                         -- B 端
    uid             VARCHAR(64),                         -- C 端

    created_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_feedback_run ON feedback (run_id);
CREATE INDEX ix_feedback_assistant ON feedback (assistant_id, created_at DESC);
```

### 8.4.5 hermes-agent → pheromoneai 迁移 ALTER 脚本

如果是从 hermes-agent 升级而非全新部署，按 §8.4.1-8.4.4 完整 DDL 增量补字段：

```sql
-- runs 表：pheromoneai 新增字段（hermes-agent 原表已有主键/状态/输入输出/时间戳）
ALTER TABLE runs ADD COLUMN IF NOT EXISTS worker_id VARCHAR(128);
ALTER TABLE runs ADD COLUMN IF NOT EXISTS last_heartbeat_time TIMESTAMPTZ;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS priority INTEGER DEFAULT 0;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS uid VARCHAR(64);
ALTER TABLE runs ADD COLUMN IF NOT EXISTS source VARCHAR(32) DEFAULT 'web';

-- A2A 扩展 (详见 12-a2a-protocol.md)
ALTER TABLE runs ADD COLUMN IF NOT EXISTS caller_agent_id VARCHAR(64);
ALTER TABLE runs ADD COLUMN IF NOT EXISTS caller_run_id VARCHAR(64);
ALTER TABLE runs ADD COLUMN IF NOT EXISTS a2a_session_id VARCHAR(64);
ALTER TABLE runs ADD COLUMN IF NOT EXISTS a2a_wait_mode BOOLEAN;

-- 计量
ALTER TABLE runs ADD COLUMN IF NOT EXISTS input_tokens INTEGER DEFAULT 0;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS output_tokens INTEGER DEFAULT 0;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS total_tokens INTEGER DEFAULT 0;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS duration_ms BIGINT DEFAULT 0;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS started_at TIMESTAMPTZ;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ;

-- threads_meta
ALTER TABLE threads_meta ADD COLUMN IF NOT EXISTS thread_type VARCHAR(32) DEFAULT 'user';
ALTER TABLE threads_meta ADD COLUMN IF NOT EXISTS parent_agent_id VARCHAR(64);
ALTER TABLE threads_meta ADD COLUMN IF NOT EXISTS uid VARCHAR(64);
ALTER TABLE threads_meta ADD COLUMN IF NOT EXISTS last_run_at TIMESTAMPTZ;

-- 索引（如缺则补建）
CREATE INDEX IF NOT EXISTS ix_runs_fetch ON runs (priority DESC, created_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS ix_runs_heartbeat ON runs (last_heartbeat_time) WHERE status = 'running';
CREATE INDEX IF NOT EXISTS ix_runs_thread ON runs (thread_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ix_runs_assistant ON runs (assistant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ix_runs_caller ON runs (caller_run_id) WHERE caller_run_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS ix_runs_a2a_session ON runs (a2a_session_id) WHERE a2a_session_id IS NOT NULL;
```

> eino 管理的表（`checkpoints` / `checkpoint_writes` / `store`）由 eino 自动迁移，pheromoneai 不维护其 DDL。详见 eino 文档。

---

## 8.5 全局实体关系图

```
┌─────────────────────┐       ┌──────────────────────┐
│      users (B端)     │       │  agent_api_tokens     │
│  user_id (PK)        │ 1──N  │  agent_id (FK)        │
└─────────┬───────────┘       └──────────────────────┘
          │
          │ N:N (team_members)         N:N (agent_members)
          ▼                              │
┌──────────────────┐                     │
│      teams        │                     │
│  team_id (PK)     │                     │
└────────┬─────────┘                     │
         │ 1:N (team_id)                 │
         ▼                              ▼
┌────────────────────────────────────────────────────────────┐
│                      agents ★                               │
│  agent_id (PK) | name, soul, model, status                  │
│  team_id (FK) | visibility | created_by (审计)               │
└──┬────────┬────────┬──────────┬──────────┬────────────────┘
   │        │        │          │          │
   │ N:N    │ N:N    │ 1:N      │ 1:N      │ 1:N
   ▼        ▼        ▼          ▼          ▼
┌────────┐┌───────┐┌────────┐┌──────────┐┌──────────────────┐
│ agent_ ││agent_ ││agent_  ││agent_    ││run_approvals     │
│skills  ││mcp_   ││channels││memories  ││run_id | tool_name│
│        ││servers││JSONB   ││uid+agent ││status | approver │
└──┬─────┘└──┬────┘│channel ││memory_   │└──────────────────┘
   │         │     │_type   ││type+fact │
   ▼         ▼     └────────┘│_category │
┌────────┐┌───────┐          │embedding │
│skills  ││mcp_   │          └──────────┘
│registry││servers│
│S3/MinIO││       │
└────────┘└───────┘

┌────────────────────┐       ┌──────────────────────┐
│  user_mappings (C端)│       │  channel_routes       │
│  uid | source | id  │       │  agent_id | route_key │
└────────────────────┘       └──────────┬───────────┘
                                        │ references
                                        ▼
                               ┌────────────────────┐
                               │ platform_channels   │
                               │ channel_type | cred │
                               └────────────────────┘

┌──────────────────────────────────────┐
│  runs (扩展)                   │
│  run_id | thread_id | assistant_id    │
│  caller_agent_id | worker_id | ...    │
└──────────────────────────────────────┘
```

---

## 8.6 迁移方案

### 8.6.1 迁移顺序

```
 1. 存储就绪（S3/MinIO 或数据库 BLOB 方案确定）
 2. users + user_identities ← 预置平台管理员；OIDC 首次登录自动建账号
 3. teams + team_members    ← 创建默认 Team，将现有用户加入
 4. skills_registry         ← 将 SKILL.md 文件上传至存储，元数据入表
 5. mcp_servers             ← extensions_config.json
 6. agents                  ← hermes-agent 中的 SOUL.md + config.yaml（含 team_id + visibility 默认值）
 7. agent_members           ← 手动：将 Agent 创建者加入 agent_members（role=admin）
 8. agent_skills            ← agents.config.yaml.skills
 9. agent_mcp_servers       ← agents.config.yaml.mcp_servers
10. agent_memories          ← 历史 memory.json 中的 context/facts 字段
11. user_mappings           ← C 端历史用户 uid 分析+绑定
12. run_approvals           ← 历史 approvals.yaml 记录
13. agent_api_tokens        ← 新建（无历史数据）
```

### 8.6.2 agents：文件 → 表

迁移逻辑（文字描述）：

1. 遍历 hermes-agent 的 `.eino/agents/*/` 目录，每个目录对应一个 Agent
2. 读取 `SOUL.md`（全文写入 `agents.soul`）和 `config.yaml`（写入各对应字段）
3. 生成 `agent_id`（如 `agent-{uuid[:8]}`），`team_id` 填默认 Team，`visibility` 默认 `private`，`status` 默认 `published`
4. 将原 `created_by` 用户插入 `agent_members`（role=admin）
5. 按 `config.yaml.skills` 关联 `agent_skills`，按 `config.yaml.mcp_servers` 关联 `agent_mcp_servers`
6. 将 `model` 字段值映射为 `team_models.id`（需先创建模型记录）
7. 迁移完成后将原文件重命名为 `*.migrated` 备份

### 8.6.3 memory：JSON → 表

迁移逻辑（文字描述）：

1. 遍历 `users/{uid}/agents/{name}/memory.json` 文件
2. **Context 字段**（6 个：workContext / personalContext / topOfMind / recentMonths / earlierContext / longTermBackground）：写入 `agent_memories`，`memory_type` 对应下划线格式（如 `work_context`），`content_md5 = 'context'`（固定值，表示这是 context 类型而非 fact）
3. **Facts 数组**：每条写入 `agent_memories`，`memory_type = 'fact'`，`content_md5 = md5(content.strip().lower())`，`confidence` 和 `fact_category` 从原 JSON 读取
4. 迁移完成后重命名原文件为 `*.migrated` 备份

### 8.6.4 approvals：YAML → 表

迁移逻辑（文字描述）：

1. 遍历 `.eino/data/users/{uid}/approvals.yaml`
2. 每条 `records[]` 条目写入 `run_approvals`：`tool_name`、`tool_input`（原 `original_args`）、`status`（原 `action`）、`approver_uid`（原 `user_id`）、`modified_input`（原 `modified_args`）、`comment`（原 `reason`）等字段对应写入
3. 迁移完成后重命名原文件为 `*.migrated` 备份

---

## 8.7 查询示例

### 8.7.1 Agent 市场（按 Team + visibility）

```sql
-- 列出当前用户可用的 Agent (同 Team 全部 + 其他 Team 的 public)
SELECT a.agent_id, a.name, a.description, a.avatar, a.visibility,
       t.name as team_name,
       COUNT(DISTINCT r.run_id) as calls_7d
FROM agents a
JOIN teams t ON a.team_id = t.team_id
LEFT JOIN runs r ON r.assistant_id = a.agent_id AND r.created_at > NOW() - INTERVAL '7 days'
WHERE a.status = 'published' AND a.deleted_at IS NULL
  AND (
    a.team_id = $current_user_team_id    -- 同 Team: 含 private
    OR a.visibility = 'public'           -- 跨 Team: 仅 public
  )
GROUP BY a.agent_id, t.team_id ORDER BY a.created_at DESC;
```

### 8.7.2 Agent 详情 (含能力清单)

```sql
SELECT a.*,
    COALESCE(json_agg(DISTINCT s.name) FILTER (WHERE s.name IS NOT NULL), '[]') as skills,
    COALESCE(json_agg(DISTINCT m.name) FILTER (WHERE m.name IS NOT NULL), '[]') as mcp_servers
FROM agents a
LEFT JOIN agent_skills ags ON a.agent_id = ags.agent_id
LEFT JOIN skills_registry s ON ags.skill_id = s.skill_id
LEFT JOIN agent_mcp_servers ams ON a.agent_id = ams.agent_id
LEFT JOIN mcp_servers m ON ams.mcp_server_id = m.mcp_server_id
WHERE a.agent_id = 'agent-3f2a1b8c' GROUP BY a.agent_id;
```

### 8.7.3 Agent 间调用统计

```sql
SELECT
    caller.agent_id as caller, caller.name as caller_name,
    target.agent_id as target, target.name as target_name,
    COUNT(*) as calls,
    AVG(EXTRACT(EPOCH FROM (r.updated_at - r.created_at))) as avg_sec
FROM runs r
JOIN agents caller ON r.caller_agent_id = caller.agent_id
JOIN agents target ON r.assistant_id = target.agent_id
WHERE r.caller_agent_id IS NOT NULL AND r.created_at > NOW() - INTERVAL '30 days'
GROUP BY caller.agent_id, caller.name, target.agent_id, target.name
ORDER BY calls DESC;
```

### 8.7.4 HITL 审批记录

```sql
-- Agent 管理员: 我的 Agent 最近的审批
SELECT tool_name, status, approver_uid, requested_at, resolved_at,
       EXTRACT(EPOCH FROM (resolved_at - requested_at)) as wait_sec
FROM run_approvals
WHERE agent_id = 'agent-rewriter' AND requested_at > NOW() - INTERVAL '7 days'
ORDER BY requested_at DESC;

-- 当前待审批
SELECT agent_id, COUNT(*) as pending,
       MAX(EXTRACT(EPOCH FROM (NOW() - requested_at))) as max_wait_sec
FROM run_approvals WHERE status = 'pending'
GROUP BY agent_id;
```

---

## 8.8 索引策略总览

| 表 | 索引 | 类型 | 用途 |
|---|------|------|------|
| `teams` | `PK(team_id)` | 主键 | Team 查询 |
| `team_members` | `PK(team_id, user_id)` | 主键 | 成员关系 |
| `team_members` | `ix_team_members_user` | 普通 | 用户所属 Team |
| `agent_members` | `PK(agent_id, user_id)` | 主键 | Agent 权限 |
| `agent_members` | `ix_agent_members_user` | 普通 | 用户可访问的 Agent |
| `agents` | `ix_agents_status` | 部分(published) | Agent 市场列表 |
| `agents` | `ix_agents_team` | 普通 | Team 下的 Agent |
| `agents` | `ix_agents_visibility` | 部分(published+public) | 跨 Team 可发现 |
| `agent_api_tokens` | `ix_tokens_hash` | 部分(bearer) | Bearer 认证 |
| `agent_api_tokens` | `ix_tokens_agent` | 普通 | 查 Agent 的所有 Token |
| `agent_memories` | `ix_am_context` | 部分(!=fact) | Context 全量加载 |
| `agent_memories` | `ix_am_embedding` | HNSW (未来) | Fact 向量检索 |
| `user_mappings` | `UNIQUE(source,src_id)` | 唯一 | 防重复绑定 |
| `user_mappings` | `ix_mappings_uid` | 普通 | 按 uid 查来源 |
| `skills_registry` | `ix_skills_enabled` | 部分(enabled) | 可用 Skill 列表 |
| `mcp_servers` | `ix_mcp_enabled` | 部分(enabled) | 可用 MCP 列表 |
| `run_approvals` | `ix_approvals_pending` | 部分(pending) | 待审批清单 |
| `run_approvals` | `ix_approvals_agent` | 复合 | Agent 审批历史 |
| `thread_data` | `ix_thread_data_uid` | 普通 | 用户工作区 |
| `channel_routes` | `ix_routes_agent` | 普通 | Agent 的路由 |
| `runs` | `ix_runs_fetch` | 部分(pending) | Worker 抢任务 |
| `runs` | `ix_runs_heartbeat` | 部分(running) | CronJob 超时巡检 |

---

## 8.9 存储分层

### 8.9.1 四层存储模型

```
PostgreSQL (结构化 + 查询):
  teams, team_members, agent_members,
  agents, agent_api_tokens, agent_channels, agent_memories,
  user_mappings, skills_registry(元数据), mcp_servers,
  runs, threads_meta, thread_data(元数据),
  run_approvals, run_events,
  checkpoints ★, feedback

S3/MinIO (不可变内容 + 版本):
  Skill ZIP 包 → 上传/下载/版本回滚/跨 Worker 共享

Redis (临时 + 事件):
  StreamBridge 事件, Memory 提取队列(Sorted Set), 身份缓存

PV 本地盘 (临时文件):
  /mnt/user-data/{workspace,uploads,outputs}/  ← Thread 结束后清理
  /mnt/skills-cache/                            ← LRU 淘汰

Git (基础设施配置):
  config.yaml ← 数据库连接、Redis地址、K8s配置
```

### 8.9.2 各层清理策略

| 数据 | 存储 | 清理 |
|------|------|------|
| Agent 定义 | PG | 软删除 |
| Agent 记忆 | PG | 90天过期 + 低置信度淘汰 + 数量上限 |
| eino Checkpoint | PG | Run结束时清 + CronJob每日兜底 |
| Run Events | PG | 定期清理(保留N天) |
| HITL 审批记录 | PG | 保留不删(审计) |
| Skill ZIP | MinIO | 保留历史版本 |
| Thread 临时文件 | PV | Thread结束后清理 |
| Redis 事件 | Redis | TTL + MAXLEN |

---

## 8.10 记忆向量专题

### 8.10.1 Redis 防抖队列与上下文暂存

MemoryMiddleware 在每个 run 完成后触发。对话内容暂存 Redis，调度信息存在 Sorted Set。

**数据来源**：eino `state["messages"]`，经 `filter_messages_for_memory()` 过滤（只保留 user + 最终 AI 回复，去掉工具调用和中间思考）。

**Redis 结构**：

```
1. 防抖调度队列 (Sorted Set)
   ┌─────────────────────────────────────────────────────────┐
   │ Key:     memory:queue                                   │
   │ 类型:    Sorted Set                                     │
   │ Member:  "{uid}:{agent_id}"                             │
   │ Score:   Unix 时间戳 — 下次最早可处理时间                  │
   │                                                        │
   │ 例: ZADD memory:queue 1718928030 "u_001:agent-translator"│
   │                                                        │
   │ Member 已存在 → 只更新 score → 防抖窗口重置               │
   │ 只存调度信息，不存对话内容                                 │
   └─────────────────────────────────────────────────────────┘

2. 对话上下文暂存 (String, TTL 300s)
   ┌─────────────────────────────────────────────────────────┐
   │ Key:     memory:ctx:{uid}:{agent_id}:{thread_id}        │
   │ 类型:    String (JSON)                                  │
   │ TTL:     300s                                           │
   │                                                        │
   │ 例:                                                     │
   │ SET memory:ctx:u_001:agent-translator:thread-42         │
   │ '{                                                     │
   │   "thread_id": "thread-42",                             │
   │   "agent_id": "agent-translator",                      │
   │   "uid": "u_001",                                       │
   │   "messages": [                                         │
   │     {"role":"user","content":"帮我把产品介绍翻译成英文"},  │
   │     {"role":"assistant","content":"Product Intro..."},  │
   │     {"role":"user","content":"很好，这次也很满意"}        │
   │   ],                                                   │
   │   "correction_detected": false,                         │
   │   "reinforcement_detected": true                        │
   │ }' EX 300                                              │
   │                                                        │
   │ 大小: 典型 2-20KB，截断保护: 最多 10 条消息、每条 ≤5000 字│
   └─────────────────────────────────────────────────────────┘
```

**完整写入时序**：

```
run 完成 → MemoryMiddleware（eino callback Handler 或 adk Middleware 实现）
  │
  ├─ 1. 从 eino 对话历史中过滤出 user + 最终 AI 回复消息（去掉工具调用中间步骤）
  │
  ├─ 2. SET memory:ctx:{uid}:{agent_id}:{thread_id} '{...}' EX 300
  │
  ├─ 3. ZADD memory:queue {now+30s} "{uid}:{agent_id}"
  │
  └─ 4. 30s 后，提取 goroutine:
        ├─ ZRANGEBYSCORE memory:queue 0 {now} → 到期
        ├─ ZREM → 原子认领（多 Worker 互斥）
        ├─ GET memory:ctx:{uid}:{agent_id}:{thread_id} → 取上下文
        ├─ 调 LLM 提取事实和 context 更新
        ├─ DEL memory:ctx:... （清理上下文）
        └─ UPSERT agent_memories
```

### 8.10.2 写入: 对话 → 向量 → 存储

```
对话完成 → MemoryMiddleware → Redis 防抖队列(30s)
  │
  ├─ 加载最近 50 条已有记忆 (给 LLM 做去重参考)
  │   SELECT memory_type, content, confidence, id
  │   FROM agent_memories
  │   WHERE uid=$uid AND agent_id=$aid
  │   ORDER BY updated_at DESC LIMIT 50
  │
  ├─ 调 LLM 提取 → 增量更新，不是全量覆盖
  │   LLM 返回:
  │   {
  │     "topOfMind": {"summary": "...", "shouldUpdate": true},
  │     "facts": [
  │       {"content":"...","category":"preference","confidence":0.92,
  │        "update_existing": null},     ← 新 fact
  │       {"content":"...","category":"preference","confidence":0.95,
  │        "update_existing": "id_7"}    ← 更新已有 fact，只提高置信度
  │     ]
  │   }
  │
  ├─ Context 字段 (6个): 不向量化
  │   UPSERT (uid, agent_id, memory_type, content='context')
  │
  └─ Facts: 每条调 Embedding API → 向量化 → UPSERT
      content_md5 = md5(content.strip().lower())  ← 精确去重 (第三层)
      embedding = embed(content)                   ← Embedding API
      UPSERT ON CONFLICT (uid, agent_id, memory_type='fact', content_md5) ...
```

### 8.10.3 去重三层防护

```
问题: "翻译风格应专业但不失亲和力" 和 "翻译应保持专业且具有亲和力的风格"
      意思完全相同，但 content_md5 不同 → 会新增重复记忆

┌─────────────────────────────────────────────────────────────┐
│ 第一层: LLM 提取时主动去重 (主防线, 覆盖率 ~90%)             │
│                                                              │
│ LLM 提取 Prompt 中包含已有记忆:                               │
│   "已有记忆:                                                 │
│    - [id:7] '翻译风格应专业但不失亲和力' (置信度 0.85)        │
│                                                              │
│    如果新对话中的信息和已有记忆语义相同，标记 update_existing   │
│    而不是创建新 fact。语义相同但置信度应提高时也标记。          │
│                                                              │
│    如果是全新信息，update_existing 填 null。"                  │
│                                                              │
│ LLM 返回: {"content":"...", "update_existing": "id_7"}       │
│ → UPDATE agent_memories SET confidence=0.90 WHERE id=7       │
│ → 不创建新行                                                  │
└─────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────┐
│ 第二层: 向量相似度兜底 (安全网, CronJob 每天跑, 阈值 0.95)     │
│                                                              │
│ 扫所有 fact 的 embedding，两两算 cosine similarity:            │
│                                                              │
│   fact_a.embedding = [0.023, -0.451, 0.789, ...]            │
│   fact_b.embedding = [0.025, -0.448, 0.792, ...]            │
│   similarity = cosine(fact_a, fact_b) = 0.97 > 0.95         │
│   → 合并: 保留置信度高的, 删除低的                              │
│                                                              │
│ 阈值设 0.95 (非常高): 避免误杀相似但不相同的 fact               │
│ 例: "偏好英式拼写" vs "偏好英式语法" → similarity ~0.85 → 不合并│
└─────────────────────────────────────────────────────────────┘

┌─────────────────────────────────────────────────────────────┐
│ 第三层: content_md5 精确去重 (底线, UPSERT 时自动)             │
│                                                              │
│ 完全相同的文本 → content_md5 相同 → ON CONFLICT DO UPDATE     │
│ 只更新 confidence 和时间, 不新增                                │
└─────────────────────────────────────────────────────────────┘
```

### 8.10.4 检索: Context 全量 + Facts 混合搜索

```
Agent 启动 → make_lead_agent()

  ├─ Step 1: 全量加载 Context (6条, 不走搜索)
  │     SELECT memory_type, content FROM agent_memories
  │     WHERE uid=$uid AND agent_id=$aid AND memory_type != 'fact'
  │     → 最多 6 行，直接注入 prompt

  └─ Step 2: 混合搜索 Facts
        query_text = 用户消息原文  ← 直接原文，不需要 LLM 提取关键词

        关键词搜索 (PG full-text, 自动分词):
          SELECT content, confidence, fact_category
          WHERE to_tsvector('simple', content)
             @@ plainto_tsquery('simple', $query_text)
          ORDER BY ts_rank(...) DESC LIMIT 30

        向量搜索 (pgvector):
          query_emb = embed(query_text)    ← 整句向量化
          SELECT content, confidence, fact_category,
                 1 - (embedding <=> $query_emb) as sim
          ORDER BY embedding <=> $query_emb LIMIT 30

        RRF 融合 → 置信度×时效性加权 → Top-10
```

### 8.10.5 Embedding 模型

| 模型 | 维度 | 适用 |
|------|------|------|
| OpenAI text-embedding-3-small | 1536 | 首选 |
| 阿里通义 text-embedding-v4 | 1024 | 中文为主 |
| BGE-M3 (本地) | 1024 | 数据安全要求高 |

### 8.10.6 向量索引

```
< 10,000 条 → 暴力扫描 (< 5ms)
10K~100K    → IVF (lists=100, probes=10, 召回率 95%+)
> 100K      → HNSW (m=16, ef_construction=200, 召回率 99%+)
```

### 8.10.7 缓存策略 (可选优化)

```
L1 (Run内):  同轮对话不重复查记忆   — 缓存: 检索结果列表
L2 (Worker): LRU(uid,aid,query_hash) — 缓存: 检索结果列表
L3 (Redis):  content_md5 → embedding — 缓存: embedding 向量, 相同文本不重复调 API
```
