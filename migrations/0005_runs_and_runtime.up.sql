-- 0005_runs_and_runtime: execution + event-sourcing runtime schema.
--
-- DDL aligns with docs/design/08-database-schema.md §8.4.1 (runs), §8.4.2
-- (threads_meta), §8.4.3 (run_events), §8.4.4 (feedback), and the HITL/eval
-- extensions. This is a fresh, complete schema (NOT an incremental ALTER on
-- top of hermes-agent); pheromoneai is a greenfield project.
--
-- No FKs point at runs/threads_meta from the event/audit tables:
--   runs.assistant_id        -> agents.agent_id   NO FK (Agent soft/purge delete
--                                                   must not CASCADE away run
--                                                   history; see design.md)
--   run_events.run_id        -> runs.run_id       NO FK (separate retention)
--   feedback.run_id          -> runs.run_id       NO FK
--   run_approvals.run_id     -> runs.run_id       NO FK
-- Consistency is the application layer's responsibility.
--
-- checkpoints table is intentionally NOT created here: eino's CheckPointStore
-- manages its own table schema at worker startup (design.md).

-- ----------------------------------------------------------------------------
-- runs: run execution record + task queue (design §8.4.1). Doubles as the
--   Worker task queue (Advisory Lock + SELECT ... FOR UPDATE SKIP LOCKED over
--   the status='pending' partial index ix_runs_fetch).
-- ----------------------------------------------------------------------------
CREATE TABLE runs (
    run_id              VARCHAR(64)  PRIMARY KEY,
    thread_id           VARCHAR(64)  NOT NULL,
    assistant_id        VARCHAR(64)  NOT NULL,
    user_id             VARCHAR(64),
    uid                 VARCHAR(64),
    source              VARCHAR(32)  NOT NULL DEFAULT 'web',
    input               JSONB        NOT NULL DEFAULT '{}'::jsonb,
    output              JSONB,
    metadata_json       JSONB        NOT NULL DEFAULT '{}'::jsonb,
    status              VARCHAR(16)  NOT NULL DEFAULT 'pending',
    error_message       TEXT,
    worker_id           VARCHAR(128),
    last_heartbeat_time TIMESTAMPTZ,
    priority            INTEGER      NOT NULL DEFAULT 0,
    caller_agent_id     VARCHAR(64),
    caller_run_id       VARCHAR(64),
    a2a_session_id      VARCHAR(64),
    a2a_wait_mode       BOOLEAN,
    input_tokens        INTEGER      NOT NULL DEFAULT 0,
    output_tokens       INTEGER      NOT NULL DEFAULT 0,
    total_tokens        INTEGER      NOT NULL DEFAULT 0,
    duration_ms         BIGINT       NOT NULL DEFAULT 0,
    created_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    started_at          TIMESTAMPTZ,
    completed_at        TIMESTAMPTZ,

    CONSTRAINT chk_runs_status CHECK (status IN (
        'pending','running','success','failed','cancelled','timeout','interrupted'
    )),
    CONSTRAINT chk_runs_source CHECK (source IN (
        'web','api','feishu','dingtalk','wecom','a2a','eval','sandbox','kafka'
    ))
);

-- Worker task-queue fetch: priority-then-FIFO over pending rows. Partial so the
-- index only covers the queue hot path, not the full run history.
CREATE INDEX ix_runs_fetch      ON runs (priority DESC, created_at) WHERE status = 'pending';
-- Heartbeat-reaper scan (cronjobs): find running rows whose heartbeat is stale.
CREATE INDEX ix_runs_heartbeat  ON runs (last_heartbeat_time) WHERE status = 'running';
-- Thread history (join / replay) by newest-first.
CREATE INDEX ix_runs_thread     ON runs (thread_id, created_at DESC);
-- Per-Agent run listing.
CREATE INDEX ix_runs_assistant  ON runs (assistant_id, created_at DESC);
-- A2A caller lookup (the caller's run links to the callee run).
CREATE INDEX ix_runs_caller     ON runs (caller_run_id) WHERE caller_run_id IS NOT NULL;
-- A2A session grouping (gather all runs in one a2a_session).
CREATE INDEX ix_runs_a2a_session ON runs (a2a_session_id) WHERE a2a_session_id IS NOT NULL;
-- Eval-run filtering via metadata_json.eval marker. Expression + partial: only
-- rows carrying the eval key are indexed, and the value is extracted for filter.
CREATE INDEX ix_runs_eval       ON runs ((metadata_json->>'eval')) WHERE metadata_json ? 'eval';

COMMENT ON TABLE  runs                  IS 'run execution record + Worker task queue; assistant_id intentionally has no FK (Agent delete must not erase run history)';
COMMENT ON COLUMN runs.assistant_id     IS 'references agents.agent_id; no FK by design (audit retention survives Agent purge; app-layer validated)';
COMMENT ON COLUMN runs.source           IS 'web/api/feishu/dingtalk/wecom/a2a/eval/sandbox/kafka (CHECK constrained)';
COMMENT ON COLUMN runs.status           IS 'pending/running/success/failed/cancelled/timeout/interrupted (CHECK constrained); interrupted = HITL wait or cancel-with-checkpoint';
COMMENT ON COLUMN runs.metadata_json    IS 'convention keys: eval/sandbox/interrupted_by/tool_call_id/token_preallocated/caller_run_id (see design.md)';
COMMENT ON COLUMN runs.priority         IS 'higher = fetched first by Worker queue scan (ix_runs_fetch)';
COMMENT ON COLUMN runs.caller_run_id    IS 'A2A: the caller run that initiated this run (no FK; caller may be external)';

-- ----------------------------------------------------------------------------
-- threads_meta: thread metadata (design §8.4.2). A thread groups runs in one
--   conversation context. thread_type distinguishes user chat / A2A session /
--   channel / eval / sandbox for reporting filters.
-- ----------------------------------------------------------------------------
CREATE TABLE threads_meta (
    thread_id       VARCHAR(64)  PRIMARY KEY,
    assistant_id    VARCHAR(64)  NOT NULL,
    user_id         VARCHAR(64),
    uid             VARCHAR(64),
    thread_type     VARCHAR(32)  NOT NULL DEFAULT 'user',
    parent_agent_id VARCHAR(64),
    title           VARCHAR(256),
    metadata_json   JSONB        NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    last_run_at     TIMESTAMPTZ,

    CONSTRAINT chk_threads_type CHECK (thread_type IN (
        'user','a2a_session','channel','eval','sandbox'
    ))
);

CREATE INDEX ix_threads_assistant ON threads_meta (assistant_id, last_run_at DESC);
CREATE INDEX ix_threads_user      ON threads_meta (user_id, last_run_at DESC) WHERE user_id IS NOT NULL;
CREATE INDEX ix_threads_uid       ON threads_meta (uid, last_run_at DESC) WHERE uid IS NOT NULL;
-- Non-user threads (a2a/channel/eval/sandbox) are a reporting minority; index
-- only them so the common user-thread path isn't bloated.
CREATE INDEX ix_threads_type      ON threads_meta (thread_type) WHERE thread_type != 'user';

COMMENT ON TABLE  threads_meta           IS 'thread metadata; groups runs in one conversation context';
COMMENT ON COLUMN threads_meta.thread_type IS 'user/a2a_session/channel/eval/sandbox (CHECK constrained)';
COMMENT ON COLUMN threads_meta.assistant_id IS 'references agents.agent_id; no FK (same audit-retention rationale as runs)';

-- ----------------------------------------------------------------------------
-- run_events: event audit + history replay (design §8.4.3). Real-time events
--   flow over Redis Stream; Worker flushes the Stream to run_events on run
--   completion, then trims the Stream key. No run_id FK: run_events may outlive
--   runs (longer retention policy), lifecycle managed by the app layer.
-- ----------------------------------------------------------------------------
CREATE TABLE run_events (
    id          BIGSERIAL    PRIMARY KEY,
    run_id      VARCHAR(64)  NOT NULL,
    thread_id   VARCHAR(64)  NOT NULL,
    event_type  VARCHAR(32)  NOT NULL,
    payload     JSONB        NOT NULL DEFAULT '{}'::jsonb,
    seq         BIGINT       NOT NULL,
    created_at  TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_run_events_type CHECK (event_type IN (
        'token','thinking','tool_call','tool_result','error','end','interrupt','resume','quota_warn'
    ))
);

CREATE INDEX ix_run_events_run    ON run_events (run_id, seq);
CREATE INDEX ix_run_events_thread ON run_events (thread_id, created_at DESC);

COMMENT ON TABLE  run_events            IS 'event audit + history replay; flushed from Redis Stream on run completion; run_id has no FK (separate retention)';
COMMENT ON COLUMN run_events.event_type  IS 'token/thinking/tool_call/tool_result/error/end/interrupt/resume/quota_warn (CHECK constrained)';
COMMENT ON COLUMN run_events.seq         IS 'per-run monotonic sequence; (run_id, seq) is the replay order';

-- ----------------------------------------------------------------------------
-- feedback: user rating on a run's output (design §8.4.4). rating is nullable
--   (a user may leave only a comment) and 1-5 when present.
-- ----------------------------------------------------------------------------
CREATE TABLE feedback (
    id            BIGSERIAL    PRIMARY KEY,
    run_id        VARCHAR(64)  NOT NULL,
    thread_id     VARCHAR(64)  NOT NULL,
    assistant_id  VARCHAR(64)  NOT NULL,
    rating        SMALLINT,
    comment       TEXT,
    tags          JSONB        NOT NULL DEFAULT '[]'::jsonb,
    user_id       VARCHAR(64),
    uid           VARCHAR(64),
    created_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_feedback_rating CHECK (rating IS NULL OR rating BETWEEN 1 AND 5)
);

CREATE INDEX ix_feedback_run       ON feedback (run_id);
CREATE INDEX ix_feedback_assistant ON feedback (assistant_id, created_at DESC);

COMMENT ON TABLE  feedback          IS 'user rating on a run output; rating nullable, 1-5 when present (CHECK constrained)';
COMMENT ON COLUMN feedback.rating   IS '1-5 integer; NULL when only a comment is left';

-- ----------------------------------------------------------------------------
-- run_approvals: Human-in-the-Loop tool-call approval records. A run enters the
--   `interrupted` status while a pending approval waits; resolving it (approve /
--   reject / modify) lets the Worker resume or fail the run.
-- ----------------------------------------------------------------------------
CREATE TABLE run_approvals (
    id              BIGSERIAL    PRIMARY KEY,
    run_id          VARCHAR(64)  NOT NULL,
    thread_id       VARCHAR(64)  NOT NULL,
    tool_name       VARCHAR(128) NOT NULL,
    tool_input      JSONB        NOT NULL,
    status          VARCHAR(16)  NOT NULL DEFAULT 'pending',
    approver_uid    VARCHAR(64),
    approver_source VARCHAR(32),
    modified_input  JSONB,
    comment         TEXT,
    requested_at    TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    resolved_at     TIMESTAMPTZ,
    agent_id        VARCHAR(64)  NOT NULL,

    CONSTRAINT chk_approvals_status CHECK (status IN (
        'pending','approved','rejected','modified'
    ))
);

CREATE INDEX ix_approvals_run    ON run_approvals (run_id);
CREATE INDEX ix_approvals_agent  ON run_approvals (agent_id, requested_at DESC);
CREATE INDEX ix_approvals_uid    ON run_approvals (approver_uid, requested_at DESC);
-- HITL poll: list pending approvals awaiting resolution. Partial for size.
CREATE INDEX ix_approvals_pending ON run_approvals (status) WHERE status = 'pending';

COMMENT ON TABLE  run_approvals            IS 'HITL tool-call approval records; a pending approval holds the run in interrupted status';
COMMENT ON COLUMN run_approvals.status      IS 'pending/approved/rejected/modified (CHECK constrained)';
COMMENT ON COLUMN run_approvals.modified_input IS 'populated only when status=modified (approver edited the tool input before approving)';

-- ----------------------------------------------------------------------------
-- thread_data: thread workspace file metadata (design §8.4.5). Actual file
--   bytes live on a PV / object store; this table only tracks the manifest so
--   the UI can list and clean up workspace / uploaded / output files.
-- ----------------------------------------------------------------------------
CREATE TABLE thread_data (
    thread_id       VARCHAR(64)  PRIMARY KEY,
    uid             VARCHAR(64)  NOT NULL,
    workspace_files JSONB        NOT NULL DEFAULT '[]'::jsonb,
    uploaded_files  JSONB        NOT NULL DEFAULT '[]'::jsonb,
    output_files    JSONB        NOT NULL DEFAULT '[]'::jsonb,
    created_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

CREATE INDEX ix_thread_data_uid ON thread_data (uid);

COMMENT ON TABLE thread_data IS 'thread workspace file manifest; actual files on PV/object store, this table lists them for UI + cleanup';

-- ----------------------------------------------------------------------------
-- company_config: instance-level runtime config (design §8.3.13). Key/value
--   with JSONB values so types stay flexible without schema churn. Seeded with
--   platform defaults; default_model stays null until team_models lands
--   (model-management proposal) and is backfilled.
-- ----------------------------------------------------------------------------
CREATE TABLE company_config (
    config_key   VARCHAR(128) PRIMARY KEY,
    config_value JSONB        NOT NULL,
    description  TEXT         NOT NULL DEFAULT '',
    updated_at   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by   VARCHAR(64)
);

COMMENT ON TABLE company_config IS 'instance-level runtime config (key -> JSONB value); seeded with platform defaults';

INSERT INTO company_config (config_key, config_value, description) VALUES
    ('default_model',              'null'::jsonb, 'Platform default model_id; null until team_models lands (model-management proposal backfills)'),
    ('max_concurrent_subagents',   '3'::jsonb,    'Max sub-agents an Agent may spawn concurrently'),
    ('memory_retention_days',      '90'::jsonb,   'Days to retain extracted fact memories before purge'),
    ('session_idle_timeout_hours', '24'::jsonb,   'Idle hours before a thread session is considered expired'),
    ('agent_delete_retention_days','30'::jsonb,   'Days a soft-deleted Agent is retained before physical purge');
