-- 0002_identity_and_org: identity & organization layer.
--
-- DDL aligns with docs/design/08-database-schema.md §8.3.-1 / §8.3.0 / §8.3.0b
-- / §8.3.8 and docs/design/03-oidc-authentication.md. This proposal defines
-- schema only; no business queries land here.
--
-- B/C side isolation is strict:
--   users + user_identities  -> B side (platform staff, JWT auth, keyed by user_id)
--   user_mappings            -> C side (IM-channel end users, keyed by uid)
-- The two sets never share rows; downstream auth reads user_id, business reads uid.

-- ----------------------------------------------------------------------------
-- users: B-side platform user main identity (design §8.3.-1)
-- ----------------------------------------------------------------------------
CREATE TABLE users (
    user_id           VARCHAR(64) PRIMARY KEY,
    display_name      VARCHAR(128),
    avatar_url        VARCHAR(512),
    is_platform_admin BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_login_at     TIMESTAMPTZ
);

COMMENT ON TABLE users IS 'B-side platform user main identity; keyed by internal stable user_id';
COMMENT ON COLUMN users.user_id           IS 'pheromoneai internal stable user PK, e.g. u_xxx; all business tables FK to it';
COMMENT ON COLUMN users.is_platform_admin IS 'platform admin flag; seeded u_admin carries TRUE pending first OIDC bind';
COMMENT ON COLUMN users.last_login_at     IS 'last successful login timestamp; null until first login';

-- ----------------------------------------------------------------------------
-- user_identities: multi-login binding to one user_id (design §8.3.-1)
-- ----------------------------------------------------------------------------
CREATE TABLE user_identities (
    id           SERIAL       PRIMARY KEY,
    user_id      VARCHAR(64)  NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    provider     VARCHAR(32)  NOT NULL,
    subject      VARCHAR(256) NOT NULL,
    display_name VARCHAR(128),
    linked_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    UNIQUE (provider, subject)
);

CREATE INDEX ix_user_identities_user ON user_identities (user_id);

COMMENT ON TABLE user_identities IS 'B-side identity bindings; one user_id may bind multiple (provider, subject)';
COMMENT ON COLUMN user_identities.provider IS 'login provider: github / phone / ldap / gitlab / ...';
COMMENT ON COLUMN user_identities.subject  IS 'provider-scoped unique id (e.g. GitHub user id)';
COMMENT ON COLUMN user_identities.user_id  IS 'FK users(user_id) ON DELETE CASCADE';

-- ----------------------------------------------------------------------------
-- user_mappings: C-side end-user cross-source identity unification (design §8.3.8)
--   No FK to users — C-side uid is isolated from B-side user_id.
-- ----------------------------------------------------------------------------
CREATE TABLE user_mappings (
    id              SERIAL       PRIMARY KEY,
    uid             VARCHAR(64)  NOT NULL,
    source          VARCHAR(32)  NOT NULL,
    source_user_id  VARCHAR(256) NOT NULL,
    display_name    VARCHAR(128),
    linked_at       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    linked_by       VARCHAR(64),
    metadata        JSONB        NOT NULL DEFAULT '{}'::jsonb,

    UNIQUE (source, source_user_id),
    UNIQUE (uid, source)
);

CREATE INDEX ix_user_mappings_uid ON user_mappings (uid);

COMMENT ON TABLE user_mappings IS 'C-side end-user identity unification across IM channels; isolated from B-side user_identities';
COMMENT ON COLUMN user_mappings.uid            IS 'C-side unified internal user id; downstream business keys on it';
COMMENT ON COLUMN user_mappings.source         IS 'origin system: web / feishu / wechat / dingtalk / kafka';
COMMENT ON COLUMN user_mappings.source_user_id IS 'original id within the source system';
COMMENT ON COLUMN user_mappings.linked_by      IS 'who linked: user / admin / auto';

-- ----------------------------------------------------------------------------
-- teams: organization container (design §8.3.0)
--   created_by references user_id but carries NO FK (audit-only, allow dangling).
-- ----------------------------------------------------------------------------
CREATE TABLE teams (
    team_id     VARCHAR(64)  PRIMARY KEY,
    name        VARCHAR(128) NOT NULL,
    description TEXT         NOT NULL DEFAULT '',
    avatar      VARCHAR(512),
    created_by  VARCHAR(64)  NOT NULL,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at  TIMESTAMPTZ
);

COMMENT ON TABLE teams IS 'organization container; soft-deleted via deleted_at';
COMMENT ON COLUMN teams.created_by IS 'creator user_id; audit-only, intentionally no FK (allow dangling after user removal)';
COMMENT ON COLUMN teams.deleted_at  IS 'soft-delete timestamp; null = active';

-- ----------------------------------------------------------------------------
-- team_members: user <-> team membership with role (design §8.3.0)
-- ----------------------------------------------------------------------------
CREATE TABLE team_members (
    team_id   VARCHAR(64)  NOT NULL REFERENCES teams(team_id) ON DELETE CASCADE,
    user_id   VARCHAR(64)  NOT NULL REFERENCES users(user_id),
    role      VARCHAR(16)  NOT NULL DEFAULT 'member',
    joined_at TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    PRIMARY KEY (team_id, user_id),
    CONSTRAINT chk_team_members_role CHECK (role IN ('owner', 'admin', 'member'))
);

CREATE INDEX ix_team_members_user ON team_members (user_id);

COMMENT ON TABLE team_members IS 'team membership + role; PK (team_id, user_id)';
COMMENT ON COLUMN team_members.role IS 'owner / admin / member (CHECK constrained)';

-- ----------------------------------------------------------------------------
-- agent_members: agent-level RBAC (design §8.3.0b)
--   agent_id FK is intentionally deferred: the agents table is created by the
--   later add-schema-agents proposal, which adds the constraint via ALTER.
--   Until then application code MUST NOT write to this table.
-- ----------------------------------------------------------------------------
CREATE TABLE agent_members (
    agent_id  VARCHAR(64)  NOT NULL,
    user_id   VARCHAR(64)  NOT NULL REFERENCES users(user_id),
    role      VARCHAR(16)  NOT NULL DEFAULT 'read',
    added_by  VARCHAR(64),
    added_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    PRIMARY KEY (agent_id, user_id),
    CONSTRAINT chk_agent_members_role CHECK (role IN ('admin', 'write', 'read'))
);

CREATE INDEX ix_agent_members_user ON agent_members (user_id);

COMMENT ON TABLE agent_members IS 'agent-level RBAC; agent_id FK deferred to add-schema-agents';
COMMENT ON COLUMN agent_members.role     IS 'admin / write / read (CHECK constrained)';
COMMENT ON COLUMN agent_members.agent_id IS 'FK agents(agent_id) added by add-schema-agents via ALTER; do not write until then';
