-- 0004_agents: Agent platform layer schema.
--
-- DDL aligns with docs/design/08-database-schema.md §8.3.1 (agents),
-- §8.3.2 (agent_api_tokens), §8.3.3 (agent_mcp_servers), §8.3.4 (agent_skills),
-- §8.3.5 (agent_memories), §8.3.6 (agent_channels), §8.3.10 (skills_registry),
-- §8.3.11 (mcp_servers) and docs/design/17-*.md (agent_quotas). This proposal
-- defines schema only; no business queries land here.
--
-- Deferred FKs completed by this migration:
--   agents.model_name        -> team_models.id   (added by model-management proposal via ALTER)
--   agent_members.agent_id   -> agents.agent_id  (added HERE via ALTER)
-- The vector extension was enabled by 0001_init; this migration assumes it.

-- ----------------------------------------------------------------------------
-- agents: Agent main entity (design §8.3.1). Agent is org-owned: belongs to a
--   team, created_by is audit-only. model_name carries NO FK yet (team_models
--   table lands with the model-management proposal).
-- ----------------------------------------------------------------------------
CREATE TABLE agents (
    agent_id              VARCHAR(64)  PRIMARY KEY,
    name                  VARCHAR(128) NOT NULL,
    description           TEXT         NOT NULL DEFAULT '',
    soul                  TEXT         NOT NULL DEFAULT '',
    avatar                VARCHAR(512),
    model_name            VARCHAR(128),
    tool_groups           JSONB        NOT NULL DEFAULT '[]'::jsonb,
    thinking_enabled      BOOLEAN      NOT NULL DEFAULT TRUE,
    reasoning_effort      VARCHAR(10)  NOT NULL DEFAULT 'medium',
    status                VARCHAR(16)  NOT NULL DEFAULT 'draft',
    team_id               VARCHAR(64)  NOT NULL REFERENCES teams(team_id),
    visibility            VARCHAR(16)  NOT NULL DEFAULT 'private',
    subagent_enabled      BOOLEAN      NOT NULL DEFAULT TRUE,
    max_concurrent_subagents INTEGER   NOT NULL DEFAULT 3,
    agent_card            JSONB,
    extra_config          JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_by            VARCHAR(64)  NOT NULL,
    created_at            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at            TIMESTAMPTZ,

    CONSTRAINT chk_agents_status     CHECK (status     IN ('draft','published','disabled','archived')),
    CONSTRAINT chk_agents_visibility CHECK (visibility IN ('private','public')),
    CONSTRAINT chk_agents_effort     CHECK (reasoning_effort IN ('low','medium','high'))
);

CREATE INDEX ix_agents_team        ON agents (team_id);
-- Hot path: list published agents. Partial to keep the index small and match
-- the common WHERE status='published' filter.
CREATE INDEX ix_agents_status      ON agents (status) WHERE status = 'published';
-- Hot path: list public+published agents (platform catalog). Partial for size.
CREATE INDEX ix_agents_visibility  ON agents (visibility) WHERE status = 'published' AND visibility = 'public';
-- Partial unique: name reusable after soft-delete (deleted_at not null frees it).
CREATE UNIQUE INDEX ix_agents_team_name ON agents (team_id, name) WHERE deleted_at IS NULL;

COMMENT ON TABLE  agents                IS 'Agent main entity; org-owned (team_id), created_by audit-only; soft-deleted via deleted_at';
COMMENT ON COLUMN agents.model_name     IS 'references team_models.id; FK added by model-management proposal via ALTER (deferred)';
COMMENT ON COLUMN agents.created_by     IS 'creator user_id; audit-only, intentionally no FK (allow dangling after user removal)';
COMMENT ON COLUMN agents.status         IS 'draft / published / disabled / archived (CHECK constrained)';
COMMENT ON COLUMN agents.visibility     IS 'private (same team only) / public (platform catalog) (CHECK constrained)';
COMMENT ON COLUMN agents.reasoning_effort IS 'low / medium / high (CHECK constrained)';
COMMENT ON COLUMN agents.agent_card     IS 'A2A Agent Card JSON; populated for A2A discovery';
COMMENT ON COLUMN agents.deleted_at     IS 'soft-delete timestamp; null = active; frees team_name uniqueness when set';

-- ----------------------------------------------------------------------------
-- agent_api_tokens: Bearer Token + AK/SK credentials (design §8.3.2).
--   Plaintext never stored: bearer keeps token_prefix + SHA-256 hash;
--   aksk keeps access_key (plaintext, lookups need it) + secret_key_encrypted.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_api_tokens (
    id                    VARCHAR(64)  PRIMARY KEY,
    agent_id              VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    token_type            VARCHAR(16)  NOT NULL,
    token_name            VARCHAR(128),
    token_prefix          VARCHAR(16),
    token_hash            VARCHAR(128),
    scopes                JSONB        NOT NULL DEFAULT '["runs:create","runs:read"]'::jsonb,
    access_key            VARCHAR(64),
    secret_key_encrypted  VARCHAR(256),
    created_at            TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_used_at          TIMESTAMPTZ,
    expires_at            TIMESTAMPTZ,
    revoked_at            TIMESTAMPTZ,

    CONSTRAINT chk_tokens_type CHECK (token_type IN ('bearer','aksk'))
);

CREATE INDEX ix_tokens_agent ON agent_api_tokens (agent_id);
-- Bearer lookup is by token_hash; aksk is looked up by access_key instead, so
-- index only the bearer rows to keep the index lean.
CREATE INDEX ix_tokens_hash  ON agent_api_tokens (token_hash) WHERE token_type = 'bearer';

COMMENT ON TABLE  agent_api_tokens              IS 'Agent API credentials: bearer tokens + AK/SK pairs; plaintext never stored';
COMMENT ON COLUMN agent_api_tokens.token_hash   IS 'SHA-256 hash of bearer token; NULL for aksk type';
COMMENT ON COLUMN agent_api_tokens.access_key   IS 'plaintext access key for aksk (lookups need it); NULL for bearer type';
COMMENT ON COLUMN agent_api_tokens.secret_key_encrypted IS 'AES-256-GCM encrypted secret key for aksk; NULL for bearer type';

-- ----------------------------------------------------------------------------
-- skills_registry: global Skill Hub (design §8.3.10). SKILL.md metadata:
--   storage URL + SHA-256 + allowed tools.
-- ----------------------------------------------------------------------------
CREATE TABLE skills_registry (
    skill_id       VARCHAR(64)  PRIMARY KEY,
    name           VARCHAR(64)  NOT NULL UNIQUE,
    description    TEXT         NOT NULL DEFAULT '',
    version        VARCHAR(16)  NOT NULL DEFAULT '1.0.0',
    skill_source   VARCHAR(16)  NOT NULL,
    storage_url    VARCHAR(1024) NOT NULL,
    storage_size   BIGINT,
    storage_sha256 VARCHAR(64),
    license        VARCHAR(64),
    compatibility  VARCHAR(500),
    allowed_tools  JSONB        NOT NULL DEFAULT '[]'::jsonb,
    enabled        BOOLEAN      NOT NULL DEFAULT TRUE,
    created_by     VARCHAR(64),
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_skills_source CHECK (skill_source IN ('builtin','custom','organization'))
);

-- Hot path: list enabled skills for capability loading. Partial for size.
CREATE INDEX ix_skills_enabled ON skills_registry (enabled) WHERE enabled = TRUE;

COMMENT ON TABLE  skills_registry            IS 'global Skill Hub registry; SKILL.md metadata (storage URL + SHA-256)';
COMMENT ON COLUMN skills_registry.skill_source IS 'builtin / custom / organization (CHECK constrained)';

-- ----------------------------------------------------------------------------
-- mcp_servers: global MCP Hub (design §8.3.11). stdio / sse / streamable_http.
-- ----------------------------------------------------------------------------
CREATE TABLE mcp_servers (
    mcp_server_id        VARCHAR(64)  PRIMARY KEY,
    name                 VARCHAR(128) NOT NULL UNIQUE,
    description          TEXT         NOT NULL DEFAULT '',
    transport_type       VARCHAR(16)  NOT NULL,
    command              VARCHAR(256),
    args                 JSONB        NOT NULL DEFAULT '[]'::jsonb,
    env                  JSONB        NOT NULL DEFAULT '{}'::jsonb,
    server_url           VARCHAR(512),
    headers              JSONB        NOT NULL DEFAULT '{}'::jsonb,
    oauth_config         JSONB,
    callback_enabled     BOOLEAN      NOT NULL DEFAULT FALSE,
    callback_param_name  VARCHAR(64),
    tool_search_enabled  BOOLEAN      NOT NULL DEFAULT FALSE,
    enabled              BOOLEAN      NOT NULL DEFAULT TRUE,
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_mcp_transport CHECK (transport_type IN ('stdio','sse','streamable_http'))
);

CREATE INDEX ix_mcp_enabled ON mcp_servers (enabled) WHERE enabled = TRUE;

COMMENT ON TABLE  mcp_servers                IS 'global MCP Hub registry; supports stdio / sse / streamable_http';
COMMENT ON COLUMN mcp_servers.transport_type IS 'stdio / sse / streamable_http (CHECK constrained)';

-- ----------------------------------------------------------------------------
-- agent_skills: Agent <-> Skill many-to-many (design §8.3.4).
--   CASCADE both sides: deleting an Agent or a Skill cleans the link.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_skills (
    agent_id       VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    skill_id       VARCHAR(64)  NOT NULL REFERENCES skills_registry(skill_id) ON DELETE CASCADE,
    load_strategy  VARCHAR(16)  NOT NULL DEFAULT 'on_demand',
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    PRIMARY KEY (agent_id, skill_id),
    CONSTRAINT chk_agent_skills_strategy CHECK (load_strategy IN ('on_demand','preload'))
);

COMMENT ON TABLE  agent_skills             IS 'Agent <-> Skill many-to-many; CASCADE both sides';
COMMENT ON COLUMN agent_skills.load_strategy IS 'on_demand (load on first use) / preload (load at agent init) (CHECK constrained)';

-- ----------------------------------------------------------------------------
-- agent_mcp_servers: Agent <-> MCP many-to-many (design §8.3.3).
--   override_config lets an Agent override a server's per-call settings.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_mcp_servers (
    agent_id         VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    mcp_server_id    VARCHAR(64) NOT NULL REFERENCES mcp_servers(mcp_server_id) ON DELETE CASCADE,
    override_config  JSONB,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY (agent_id, mcp_server_id)
);

COMMENT ON TABLE agent_mcp_servers IS 'Agent <-> MCP many-to-many; CASCADE both sides; override_config for per-Agent overrides';

-- ----------------------------------------------------------------------------
-- agent_memories: unified context + fact memory with pgvector (design §8.3.5).
--   context sub-types use a fixed content_md5 token so each sub-type occupies
--   one row; fact uses md5(content) so identical content UPSERTs.
--   VECTOR(1536) targets OpenAI text-embedding-3-small.
--   HNSW index NOT created here: brute-force beats HNSW below ~10K rows. The
--   monitoring proposal adds it (CONCURRENTLY) once fact rows cross 10K.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_memories (
    id                BIGSERIAL    PRIMARY KEY,
    uid               VARCHAR(64)  NOT NULL,
    agent_id          VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    memory_type       VARCHAR(32)  NOT NULL,
    fact_category     VARCHAR(32),
    content           TEXT         NOT NULL,
    content_md5       VARCHAR(32)  NOT NULL,
    confidence        FLOAT        NOT NULL DEFAULT 1.0,
    embedding         VECTOR(1536),
    source_thread_id  VARCHAR(64),
    access_count      INTEGER      NOT NULL DEFAULT 0,
    last_accessed_at  TIMESTAMPTZ,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    expires_at        TIMESTAMPTZ,

    UNIQUE (uid, agent_id, memory_type, content_md5),
    -- 7 memory types: 6 context sub-types + fact. fact_category applies only
    -- to fact (preference/knowledge/context/behavior/goal), NULL for the rest.
    CONSTRAINT chk_am_memory_type CHECK (memory_type IN (
        'preference','knowledge','context','behavior','goal','fact','identity'
    )),
    CONSTRAINT chk_am_fact_category CHECK (
        fact_category IS NULL OR fact_category IN ('preference','knowledge','context','behavior','goal')
    )
);

-- Hot path: pull all context memories for a (uid, agent). Partial so fact rows
-- (queried via vector distance, not this index) stay out of it.
CREATE INDEX ix_am_context ON agent_memories (uid, agent_id, memory_type) WHERE memory_type != 'fact';

COMMENT ON TABLE  agent_memories              IS 'unified context + fact memory; pgvector VECTOR(1536); HNSW index added by monitoring proposal at 10K+ fact rows';
COMMENT ON COLUMN agent_memories.memory_type  IS '7 types: preference/knowledge/context/behavior/goal/fact/identity (CHECK constrained)';
COMMENT ON COLUMN agent_memories.fact_category IS 'fact sub-category; NULL for non-fact types (CHECK constrained)';
COMMENT ON COLUMN agent_memories.content_md5  IS 'md5(content) for fact (triggers UPSERT); fixed token for context sub-types';
COMMENT ON COLUMN agent_memories.embedding    IS 'pgvector VECTOR(1536); OpenAI text-embedding-3-small dimension; NULL for non-fact types';

-- ----------------------------------------------------------------------------
-- agent_quotas: per-Agent quota config (design §17). PK = agent_id, one row
--   per Agent, CASCADE on Agent delete so soft-delete + purge cleans quotas.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_quotas (
    agent_id              VARCHAR(64) PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE,
    total_tokens_limit    BIGINT,
    total_tokens_window   VARCHAR(16) NOT NULL DEFAULT 'month',
    per_user_daily_limit  INTEGER,
    per_user_hourly_limit INTEGER,
    rpm_limit             INTEGER,
    soft_limit            BOOLEAN     NOT NULL DEFAULT FALSE,
    enabled               BOOLEAN     NOT NULL DEFAULT TRUE,
    updated_by            VARCHAR(64),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_quotas_window CHECK (total_tokens_window IN ('day','week','month'))
);

COMMENT ON TABLE  agent_quotas                 IS 'per-Agent quota config; PK = agent_id (one row per Agent); CASCADE on Agent delete';
COMMENT ON COLUMN agent_quotas.total_tokens_window IS 'day / week / month (CHECK constrained); bounds Redis key naming';

-- ----------------------------------------------------------------------------
-- agent_channels: IM channel placeholder (design §8.3.6).
--   v0.2 reserved. v0.1 does NOT insert business rows; the table exists only
--   to cut v0.2 migration cost and allow manual debug inserts.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_channels (
    id              BIGSERIAL    PRIMARY KEY,
    agent_id        VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    channel_type    VARCHAR(32)  NOT NULL,
    enabled         BOOLEAN      NOT NULL DEFAULT FALSE,
    credential_json JSONB        NOT NULL DEFAULT '{}'::jsonb,
    route_config    JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    UNIQUE (agent_id, channel_type)
);

CREATE INDEX ix_channels_agent ON agent_channels (agent_id);

COMMENT ON TABLE agent_channels IS 'IM channel placeholder; v0.2 reserved, do not insert in v0.1 (application layer does not read/write)';

-- ----------------------------------------------------------------------------
-- Deferred FK: agent_members.agent_id -> agents.agent_id (added here).
--   The agents table now exists; wire up the constraint promised by 0002.
-- ----------------------------------------------------------------------------
ALTER TABLE agent_members
    ADD CONSTRAINT fk_agent_members_agent
    FOREIGN KEY (agent_id) REFERENCES agents(agent_id) ON DELETE CASCADE;
