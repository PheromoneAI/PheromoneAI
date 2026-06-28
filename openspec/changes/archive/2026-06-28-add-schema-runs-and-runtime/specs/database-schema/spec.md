## ADDED Requirements

### Requirement: runs 表完整 DDL

系统 SHALL 创建 `runs` 表，含 Worker 调度字段、A2A 字段、Token 计量字段，结构对齐 `docs/design/08-database-schema.md § 8.4.1`。

#### Scenario: 表结构

- **WHEN** 迁移 `0005_runs_and_runtime.up.sql` 执行
- **THEN** SHALL 创建 `runs`，字段至少含：
  - 主键归属：`run_id VARCHAR(64) PRIMARY KEY`、`thread_id VARCHAR(64) NOT NULL`、`assistant_id VARCHAR(64) NOT NULL`
  - 调用方：`user_id VARCHAR(64)`、`uid VARCHAR(64)`、`source VARCHAR(32) NOT NULL DEFAULT 'web'`
  - I/O：`input JSONB NOT NULL DEFAULT '{}'::jsonb`、`output JSONB`、`metadata_json JSONB NOT NULL DEFAULT '{}'::jsonb`
  - 生命周期：`status VARCHAR(16) NOT NULL DEFAULT 'pending'`、`error_message TEXT`
  - Worker：`worker_id VARCHAR(128)`、`last_heartbeat_time TIMESTAMPTZ`、`priority INTEGER DEFAULT 0 NOT NULL`
  - A2A：`caller_agent_id VARCHAR(64)`、`caller_run_id VARCHAR(64)`、`a2a_session_id VARCHAR(64)`、`a2a_wait_mode BOOLEAN`
  - 计量：`input_tokens INTEGER DEFAULT 0 NOT NULL`、`output_tokens INTEGER DEFAULT 0 NOT NULL`、`total_tokens INTEGER DEFAULT 0 NOT NULL`、`duration_ms BIGINT DEFAULT 0 NOT NULL`
  - 时间戳：`created_at`、`updated_at`、`started_at`、`completed_at`

#### Scenario: CHECK 约束

- **WHEN** 检查 runs 表约束
- **THEN** 包含：
  - CHECK `status IN ('pending','running','success','failed','cancelled','timeout','interrupted')`
  - CHECK `source IN ('web','api','feishu','dingtalk','wecom','a2a','eval','sandbox','kafka')`

#### Scenario: 索引

- **WHEN** 迁移完成
- **THEN** 存在索引：
  - `ix_runs_fetch (priority DESC, created_at) WHERE status = 'pending'`
  - `ix_runs_heartbeat (last_heartbeat_time) WHERE status = 'running'`
  - `ix_runs_thread (thread_id, created_at DESC)`
  - `ix_runs_assistant (assistant_id, created_at DESC)`
  - `ix_runs_caller (caller_run_id) WHERE caller_run_id IS NOT NULL`
  - `ix_runs_a2a_session (a2a_session_id) WHERE a2a_session_id IS NOT NULL`
  - `ix_runs_eval ((metadata_json->>'eval')) WHERE metadata_json ? 'eval'`

#### Scenario: assistant_id 不加 FK

- **GIVEN** runs 表定义
- **THEN** SHALL NOT 对 `assistant_id` 字段添加外键到 `agents`
- **AND** 保留运营审计（即使 Agent 被删除）的能力

### Requirement: threads_meta 表

系统 SHALL 创建 `threads_meta` 表存储 thread 元数据，支持按用户、Agent、类型多维查询。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `threads_meta` 含字段：
  - `thread_id VARCHAR(64) PRIMARY KEY`
  - `assistant_id VARCHAR(64) NOT NULL`
  - `user_id VARCHAR(64)`、`uid VARCHAR(64)`
  - `thread_type VARCHAR(32) NOT NULL DEFAULT 'user'`
  - `parent_agent_id VARCHAR(64)`
  - `title VARCHAR(256)`
  - `metadata_json JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `created_at`、`updated_at`、`last_run_at`
- **AND** CHECK `thread_type IN ('user','a2a_session','channel','eval','sandbox')`

#### Scenario: 索引

- **WHEN** 迁移完成
- **THEN** 存在：
  - `ix_threads_assistant (assistant_id, last_run_at DESC)`
  - `ix_threads_user (user_id, last_run_at DESC) WHERE user_id IS NOT NULL`
  - `ix_threads_uid (uid, last_run_at DESC) WHERE uid IS NOT NULL`
  - `ix_threads_type (thread_type) WHERE thread_type != 'user'`

### Requirement: run_events 表

系统 SHALL 创建 `run_events` 表用于事件审计与历史回看，不加 run_id FK 以允许独立的保留策略。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `run_events`：
  - `id BIGSERIAL PRIMARY KEY`
  - `run_id VARCHAR(64) NOT NULL`（无 FK）
  - `thread_id VARCHAR(64) NOT NULL`
  - `event_type VARCHAR(32) NOT NULL`
  - `payload JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `seq BIGINT NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
- **AND** CHECK `event_type IN ('token','thinking','tool_call','tool_result','error','end','interrupt','resume','quota_warn')`
- **AND** 索引 `ix_run_events_run (run_id, seq)` 和 `ix_run_events_thread (thread_id, created_at DESC)`

### Requirement: feedback 表

系统 SHALL 创建 `feedback` 表收集用户对 run 输出的评价。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `feedback`：
  - `id BIGSERIAL PRIMARY KEY`
  - `run_id VARCHAR(64) NOT NULL`
  - `thread_id VARCHAR(64) NOT NULL`
  - `assistant_id VARCHAR(64) NOT NULL`
  - `rating SMALLINT`
  - `comment TEXT`
  - `tags JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `user_id VARCHAR(64)`、`uid VARCHAR(64)`
  - `created_at`
- **AND** CHECK `rating IS NULL OR rating BETWEEN 1 AND 5`
- **AND** 索引 `ix_feedback_run (run_id)` 和 `ix_feedback_assistant (assistant_id, created_at DESC)`

### Requirement: run_approvals 表（HITL）

系统 SHALL 创建 `run_approvals` 表存储 Human-in-the-Loop 审批记录。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `run_approvals`：
  - `id BIGSERIAL PRIMARY KEY`
  - `run_id VARCHAR(64) NOT NULL`
  - `thread_id VARCHAR(64) NOT NULL`
  - `tool_name VARCHAR(128) NOT NULL`
  - `tool_input JSONB NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - `approver_uid VARCHAR(64)`
  - `approver_source VARCHAR(32)`
  - `modified_input JSONB`
  - `comment TEXT`
  - `requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW()`
  - `resolved_at TIMESTAMPTZ`
  - `agent_id VARCHAR(64) NOT NULL`
- **AND** CHECK `status IN ('pending','approved','rejected','modified')`
- **AND** 索引：
  - `ix_approvals_run (run_id)`
  - `ix_approvals_agent (agent_id, requested_at DESC)`
  - `ix_approvals_uid (approver_uid, requested_at DESC)`
  - `ix_approvals_pending (status) WHERE status = 'pending'`

### Requirement: thread_data 表

系统 SHALL 创建 `thread_data` 表存储 thread 工作区元数据（实际文件在 PV）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `thread_data`：
  - `thread_id VARCHAR(64) NOT NULL PRIMARY KEY`
  - `uid VARCHAR(64) NOT NULL`
  - `workspace_files JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `uploaded_files JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `output_files JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `created_at`、`updated_at`
- **AND** 索引 `ix_thread_data_uid (uid)`

### Requirement: company_config 表与种子数据

系统 SHALL 创建 `company_config` 表存储实例级配置，并预置默认配置项。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `company_config`：
  - `config_key VARCHAR(128) PRIMARY KEY`
  - `config_value JSONB NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `updated_by VARCHAR(64)`

#### Scenario: 种子数据

- **WHEN** 迁移执行
- **THEN** 至少 INSERT 以下行：
  - `('default_model', 'null'::jsonb, 'Platform default model_id')`
  - `('max_concurrent_subagents', '3'::jsonb, '...')`
  - `('memory_retention_days', '90'::jsonb, '...')`
  - `('session_idle_timeout_hours', '24'::jsonb, '...')`
  - `('agent_delete_retention_days', '30'::jsonb, '...')`

### Requirement: 迁移 0005_runs_and_runtime 可逆

系统 SHALL 提供 `0005_runs_and_runtime.down.sql` 反向 DROP。

#### Scenario: 反向迁移

- **WHEN** 执行 `migrate down 1` 到 0004
- **THEN** 依序 DROP：
  - company_config
  - thread_data
  - run_approvals
  - feedback
  - run_events
  - threads_meta
  - runs
- **AND** 不破坏 0004 及之前的表

### Requirement: Advisory Lock 抢任务 SQL 可执行

系统 SHALL 在迁移完成后允许 Worker 通过 D5 §5.4 中的 SQL（`SELECT ... FROM runs ... FOR UPDATE SKIP LOCKED`）抢任务。

#### Scenario: 抢任务 SQL 执行

- **GIVEN** 0005 迁移完成
- **WHEN** 执行 D5 §5.4 完整 CTE SQL
- **THEN** SHALL 返回最多一行（或 0 行）
- **AND** 不产生 SQL 语法错误
