-- 0008_team_models: Team-level LLM model pool + API key encryption.
--
-- DDL aligns with docs/design/08-database-schema.md §8.3.9 (team_models) and
-- the model-management spec. The team_models table was deferred from 0004
-- (which only carried a comment promising it); it lands HERE. This migration
-- also completes the deferred FK agents.model_name -> team_models.id promised
-- by 0004 (agents.model_name comment + design).
--
-- API keys are stored as AES-256-GCM ciphertext (base64) in api_key_encrypted;
-- plaintext never persists. Plaintext lives only briefly in process memory
-- (EncryptAPIKey / DecryptAPIKey / LoadModel). See internal/model/encryption.go.
--
-- agents.model_name references team_models.id (NOT name): an Agent pins a
-- specific model row so renaming the human label never silently retargets it.
-- ON DELETE SET NULL: deleting a model nulls the Agent's pin rather than
-- cascading (the Agent is left for its owner to reconfigure).

CREATE TABLE team_models (
    id                   VARCHAR(64)  PRIMARY KEY,
    team_id              VARCHAR(64)  NOT NULL REFERENCES teams(team_id) ON DELETE CASCADE,
    name                 VARCHAR(128) NOT NULL,
    provider             VARCHAR(32)  NOT NULL,
    model_name           VARCHAR(128) NOT NULL,
    api_base_url         VARCHAR(512),
    api_key_encrypted    TEXT         NOT NULL,
    default_max_tokens   INTEGER      NOT NULL DEFAULT 4096,
    default_temperature  REAL         NOT NULL DEFAULT 0.7,
    default_top_p        REAL         NOT NULL DEFAULT 1.0,
    rate_limit_per_min   INTEGER,
    max_tokens_per_day   BIGINT,
    enabled              BOOLEAN      NOT NULL DEFAULT TRUE,
    created_by           VARCHAR(64)  NOT NULL,
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_team_models_tokens CHECK (default_max_tokens > 0),
    CONSTRAINT chk_team_models_temp   CHECK (default_temperature >= 0 AND default_temperature <= 2),
    CONSTRAINT chk_team_models_top_p  CHECK (default_top_p > 0 AND default_top_p <= 1)
);

-- Hot path: list a team's models.
CREATE INDEX ix_team_models_team ON team_models (team_id);
-- A team's model labels are unique within the team (UI uses name to identify).
CREATE UNIQUE INDEX ix_team_models_team_name ON team_models (team_id, name);

COMMENT ON TABLE  team_models                       IS 'Team-level LLM model pool; API keys stored AES-256-GCM encrypted (api_key_encrypted), plaintext never persists';
COMMENT ON COLUMN team_models.id                    IS 'model id, e.g. tm-<base62>; referenced by agents.model_name (FK added below)';
COMMENT ON COLUMN team_models.provider              IS 'LLM provider key, e.g. anthropic / openai / qwen (resolved via model.RegisterProvider registry)';
COMMENT ON COLUMN team_models.model_name            IS 'provider-side model identifier, e.g. claude-sonnet-4-6, gpt-4o, qwen-max';
COMMENT ON COLUMN team_models.api_base_url          IS 'optional provider base URL override (proxy / Azure / Qwen compatible endpoint)';
COMMENT ON COLUMN team_models.api_key_encrypted     IS 'AES-256-GCM ciphertext (base64) of the provider API key; plaintext never persists';
COMMENT ON COLUMN team_models.rate_limit_per_min    IS 'optional RPM cap; enforced by rate-limit-quota proposal, stored only here';
COMMENT ON COLUMN team_models.max_tokens_per_day    IS 'optional daily token cap; enforced by rate-limit-quota proposal, stored only here';
COMMENT ON COLUMN team_models.created_by            IS 'creator user_id; audit-only, intentionally no FK (allow dangling after user removal)';

-- ----------------------------------------------------------------------------
-- Deferred FK: agents.model_name -> team_models.id (promised by 0004).
--   SET NULL on model delete: an Agent whose model is removed keeps its row
--   (its owner reconfigures); LoadModel then surfaces model_not_found.
-- ----------------------------------------------------------------------------
ALTER TABLE agents
    ADD CONSTRAINT fk_agents_model
    FOREIGN KEY (model_name) REFERENCES team_models(id) ON DELETE SET NULL;
