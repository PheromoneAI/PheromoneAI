-- 0006_eval_and_channels: evaluation subsystem + IM channel placeholders.
--
-- DDL aligns with docs/design/08-database-schema.md §8.3.7 (platform_channels /
-- channel_routes) and docs/requirements/03-*.md §3.2.3 (eval tables). The eval
-- subsystem is a global namespace (eval_* prefix, no `agent` prefix); it links
-- to agents via eval_scenarios.agent_id.
--
-- FK strategy:
--   eval_scenarios.agent_id      -> agents.agent_id         CASCADE
--   eval_scenarios.template_id   -> eval_templates          NO FK (template may be
--                                                            deleted independently)
--   eval_runs.scenario_id        -> eval_scenarios          CASCADE
--   eval_runs.agent_id           -> agents.agent_id         CASCADE
--   eval_run_results.eval_run_id -> eval_runs               CASCADE
--   eval_step_results.result_id  -> eval_run_results        CASCADE
--   eval_share_links.eval_run_id -> eval_runs               CASCADE
--   channel_routes.agent_id      -> agents.agent_id         CASCADE
--   channel_routes.channel_type  -> platform_channels       (default RESTRICT)
-- Test cases / steps / assertions are JSONB inside eval_scenarios.steps_json
-- and var_sets (whole-replace edit semantics; only "pull all by scenario" query
-- path), NOT separate tables (design.md).
--
-- Seed templates live in 0007_seed_eval_templates (separate migration so the
-- table schema and the seed data version independently).

-- ----------------------------------------------------------------------------
-- eval_templates: evaluation template library (builtin / user / organization).
--   scenario_json is a complete scenario definition; builtin rows are seeded by
--   0007. Soft-deleted via deleted_at (frees nothing structural — templates are
--   referenced by eval_scenarios.template_id with NO FK).
-- ----------------------------------------------------------------------------
CREATE TABLE eval_templates (
    template_id    VARCHAR(64)  PRIMARY KEY,
    name           VARCHAR(128) NOT NULL,
    description    TEXT         NOT NULL DEFAULT '',
    category       VARCHAR(64)  NOT NULL,
    source         VARCHAR(16)  NOT NULL DEFAULT 'builtin',
    created_by     VARCHAR(64),
    created_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    scenario_json  JSONB        NOT NULL,
    usage_count    INTEGER      NOT NULL DEFAULT 0,
    deleted_at     TIMESTAMPTZ,

    CONSTRAINT chk_eval_templates_source CHECK (source IN ('builtin','user','organization'))
);

CREATE INDEX ix_eval_templates_category ON eval_templates (category) WHERE deleted_at IS NULL;
CREATE INDEX ix_eval_templates_source   ON eval_templates (source, created_by) WHERE deleted_at IS NULL;

COMMENT ON TABLE  eval_templates            IS 'evaluation template library; builtin seeded by 0007, user/organization added at runtime; soft-deleted via deleted_at';
COMMENT ON COLUMN eval_templates.source      IS 'builtin / user / organization (CHECK constrained)';
COMMENT ON COLUMN eval_templates.scenario_json IS 'complete scenario JSON definition (steps + var_sets + eval_config); copied into eval_scenarios on use';

-- ----------------------------------------------------------------------------
-- eval_scenarios: a concrete scenario bound to one Agent. steps_json + var_sets
--   carry test cases / steps / assertions as JSONB (no separate tables).
--   template_id has NO FK: a template may be deleted while scenarios derived
--   from it persist (the snapshot is already copied into steps_json).
-- ----------------------------------------------------------------------------
CREATE TABLE eval_scenarios (
    scenario_id   VARCHAR(64)  PRIMARY KEY,
    agent_id      VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    name          VARCHAR(128) NOT NULL,
    description   TEXT         NOT NULL DEFAULT '',
    template_id   VARCHAR(64),
    eval_config   JSONB        NOT NULL DEFAULT '{}'::jsonb,
    var_sets      JSONB        NOT NULL DEFAULT '[]'::jsonb,
    steps_json    JSONB        NOT NULL,
    created_by    VARCHAR(64)  NOT NULL,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    deleted_at    TIMESTAMPTZ
);

CREATE INDEX ix_eval_scenarios_agent      ON eval_scenarios (agent_id) WHERE deleted_at IS NULL;
CREATE INDEX ix_eval_scenarios_created_by ON eval_scenarios (created_by);

COMMENT ON TABLE  eval_scenarios            IS 'evaluation scenario bound to one Agent; steps/assertions/var_sets embedded as JSONB (no separate tables)';
COMMENT ON COLUMN eval_scenarios.template_id IS 'references eval_templates.template_id; NO FK (template may be deleted independently; scenario is self-contained)';
COMMENT ON COLUMN eval_scenarios.steps_json  IS 'test steps + assertions JSON; whole-replace edit semantics';

-- ----------------------------------------------------------------------------
-- eval_runs: one evaluation run — a snapshot of scenario + agent config plus
--   aggregated pass/fail/token/latency stats. production_run_ids lists the real
--   (non-eval) runs spawned to execute the test cases.
-- ----------------------------------------------------------------------------
CREATE TABLE eval_runs (
    eval_run_id          VARCHAR(64)  PRIMARY KEY,
    scenario_id          VARCHAR(64)  NOT NULL REFERENCES eval_scenarios(scenario_id) ON DELETE CASCADE,
    agent_id             VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    snapshot_config      JSONB        NOT NULL,
    status               VARCHAR(16)  NOT NULL DEFAULT 'pending',
    total_test_cases     INTEGER      NOT NULL DEFAULT 0,
    passed_test_cases    INTEGER      NOT NULL DEFAULT 0,
    failed_test_cases    INTEGER      NOT NULL DEFAULT 0,
    error_test_cases     INTEGER      NOT NULL DEFAULT 0,
    total_steps          INTEGER      NOT NULL DEFAULT 0,
    passed_steps         INTEGER      NOT NULL DEFAULT 0,
    failed_steps         INTEGER      NOT NULL DEFAULT 0,
    total_tokens         INTEGER      NOT NULL DEFAULT 0,
    total_duration_ms    BIGINT       NOT NULL DEFAULT 0,
    avg_latency_ms       FLOAT        NOT NULL DEFAULT 0,
    production_run_ids   JSONB        NOT NULL DEFAULT '[]'::jsonb,
    started_at           TIMESTAMPTZ,
    completed_at         TIMESTAMPTZ,
    created_by           VARCHAR(64)  NOT NULL,
    created_at           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_eval_runs_status CHECK (status IN ('pending','running','completed','failed','cancelled'))
);

CREATE INDEX ix_eval_runs_scenario ON eval_runs (scenario_id, created_at DESC);
CREATE INDEX ix_eval_runs_agent    ON eval_runs (agent_id, created_at DESC);
-- In-flight runs only: partial so the index covers the queue scan, not history.
CREATE INDEX ix_eval_runs_status   ON eval_runs (status) WHERE status IN ('pending','running');

COMMENT ON TABLE  eval_runs               IS 'one evaluation run: scenario+agent snapshot + aggregated stats';
COMMENT ON COLUMN eval_runs.status         IS 'pending/running/completed/failed/cancelled (CHECK constrained)';
COMMENT ON COLUMN eval_runs.snapshot_config IS 'frozen scenario+agent config at run start (evals must be reproducible against the config that was tested)';
COMMENT ON COLUMN eval_runs.production_run_ids IS 'JSON array of real (non-eval) run_ids spawned to execute the test cases';

-- ----------------------------------------------------------------------------
-- eval_run_results: one row per test case in a run. UNIQUE(eval_run_id,
--   test_index) enforces one result per test case slot. thread_id links to the
--   run that executed this test case (eval runs use thread_id prefix eval-).
-- ----------------------------------------------------------------------------
CREATE TABLE eval_run_results (
    result_id       VARCHAR(64)  PRIMARY KEY,
    eval_run_id     VARCHAR(64)  NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE,
    test_index      INTEGER      NOT NULL,
    input_vars      JSONB        NOT NULL,
    status          VARCHAR(16)  NOT NULL DEFAULT 'pending',
    total_steps     INTEGER      NOT NULL DEFAULT 0,
    passed_steps    INTEGER      NOT NULL DEFAULT 0,
    failed_steps    INTEGER      NOT NULL DEFAULT 0,
    total_tokens    INTEGER      NOT NULL DEFAULT 0,
    duration_ms     BIGINT       NOT NULL DEFAULT 0,
    thread_id       VARCHAR(64),
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,

    UNIQUE (eval_run_id, test_index),
    CONSTRAINT chk_eval_run_results_status CHECK (status IN ('pending','running','passed','failed','error'))
);

CREATE INDEX ix_eval_run_results_run ON eval_run_results (eval_run_id);

COMMENT ON TABLE  eval_run_results            IS 'one row per test case in an eval run; UNIQUE(eval_run_id, test_index)';
COMMENT ON COLUMN eval_run_results.status      IS 'pending/running/passed/failed/error (CHECK constrained)';
COMMENT ON COLUMN eval_run_results.thread_id   IS 'the real run that executed this test case (eval thread, eval- prefix)';

-- ----------------------------------------------------------------------------
-- eval_step_results: one row per step within a test case result. Assertion
--   outcomes and LLM-judge scores stored as JSONB. UNIQUE(result_id, step_order).
-- ----------------------------------------------------------------------------
CREATE TABLE eval_step_results (
    step_result_id      VARCHAR(64)  PRIMARY KEY,
    result_id           VARCHAR(64)  NOT NULL REFERENCES eval_run_results(result_id) ON DELETE CASCADE,
    step_order          INTEGER      NOT NULL,
    step_description    TEXT         NOT NULL DEFAULT '',
    user_message        TEXT         NOT NULL DEFAULT '',
    tool_calls_json     JSONB        NOT NULL DEFAULT '[]'::jsonb,
    ai_output           TEXT         NOT NULL DEFAULT '',
    input_tokens        INTEGER      NOT NULL DEFAULT 0,
    output_tokens       INTEGER      NOT NULL DEFAULT 0,
    total_tokens        INTEGER      NOT NULL DEFAULT 0,
    latency_ms          BIGINT       NOT NULL DEFAULT 0,
    llm_judge_scores    JSONB        NOT NULL DEFAULT '{}'::jsonb,
    assertion_results   JSONB        NOT NULL DEFAULT '[]'::jsonb,
    status              VARCHAR(16)  NOT NULL DEFAULT 'pending',
    error_message       TEXT,
    started_at          TIMESTAMPTZ,
    completed_at        TIMESTAMPTZ,

    UNIQUE (result_id, step_order),
    CONSTRAINT chk_eval_step_results_status CHECK (status IN ('pending','running','passed','failed','error'))
);

CREATE INDEX ix_eval_step_results_result ON eval_step_results (result_id);

COMMENT ON TABLE  eval_step_results              IS 'one row per step within a test case result; UNIQUE(result_id, step_order)';
COMMENT ON COLUMN eval_step_results.status        IS 'pending/running/passed/failed/error (CHECK constrained)';
COMMENT ON COLUMN eval_step_results.assertion_results IS 'JSON array of assertion outcomes (deterministic + LLM-judge)';
COMMENT ON COLUMN eval_step_results.llm_judge_scores  IS 'JSON map of judge dimension -> score';

-- ----------------------------------------------------------------------------
-- eval_share_links: login-free sharing of an eval run report. share_token is
--   the PK (URL-safe random; queried only by token, so no extra index needed).
--   Optional password protection; expires_at is mandatory.
-- ----------------------------------------------------------------------------
CREATE TABLE eval_share_links (
    share_token       VARCHAR(64)  PRIMARY KEY,
    eval_run_id       VARCHAR(64)  NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE,
    created_by        VARCHAR(64)  NOT NULL,
    created_at        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    expires_at        TIMESTAMPTZ  NOT NULL,
    access_count      INTEGER      NOT NULL DEFAULT 0,
    last_accessed_at  TIMESTAMPTZ,
    require_password  BOOLEAN      NOT NULL DEFAULT FALSE,
    password_hash     VARCHAR(128)
);

CREATE INDEX ix_eval_share_expires ON eval_share_links (expires_at);
CREATE INDEX ix_eval_share_run     ON eval_share_links (eval_run_id);

COMMENT ON TABLE  eval_share_links              IS 'login-free eval report share link; share_token is PK (queried only by token)';
COMMENT ON COLUMN eval_share_links.password_hash IS 'bcrypt hash; NULL when require_password=FALSE';

-- ----------------------------------------------------------------------------
-- platform_channels: v0.2 IM channel credential placeholder (design §8.3.7).
--   v0.1 does NOT read/write this table; it exists only to cut v0.2 migration
--   cost. credential_json will hold AES-256-GCM encrypted IM credentials in
--   v0.2 (encryption layer added with the IM channel implementation).
-- ----------------------------------------------------------------------------
CREATE TABLE platform_channels (
    channel_type      VARCHAR(32) PRIMARY KEY,
    credential_json   JSONB       NOT NULL,
    enabled           BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

COMMENT ON TABLE platform_channels IS 'v0.2 IM channel credential placeholder; v0.1 reserved, do not insert (application layer does not read/write)';

-- ----------------------------------------------------------------------------
-- channel_routes: per-Agent channel routing rules (v0.2). UNIQUE(channel_type,
--   route_key) enforces one route per key per channel type.
-- ----------------------------------------------------------------------------
CREATE TABLE channel_routes (
    id            BIGSERIAL    PRIMARY KEY,
    agent_id      VARCHAR(64)  NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    channel_type  VARCHAR(32)  NOT NULL REFERENCES platform_channels(channel_type),
    route_key     VARCHAR(256) NOT NULL,
    route_config  JSONB        NOT NULL DEFAULT '{}'::jsonb,
    is_default    BOOLEAN      NOT NULL DEFAULT FALSE,
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    UNIQUE (channel_type, route_key)
);

CREATE INDEX ix_routes_agent ON channel_routes (agent_id);

COMMENT ON TABLE channel_routes IS 'v0.2 per-Agent channel routing; UNIQUE(channel_type, route_key); v0.1 reserved, do not insert';
