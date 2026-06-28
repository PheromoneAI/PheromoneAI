# Tasks

## 1. runs 表完整 DDL

- [x] 1.1 创建 `migrations/0005_runs_and_runtime.up.sql` 含 `runs` 表（D8 §8.4.1）：
  - 主键 / 归属：run_id, thread_id, assistant_id（REFERENCES agents 待业务校验，不强制 FK 避免历史 run 删 Agent 失败）
  - 调用方：user_id, uid, source CHECK in (web/api/feishu/a2a/eval/sandbox)
  - 输入输出：input JSONB, output JSONB, metadata_json JSONB DEFAULT '{}'
  - 生命周期：status CHECK in (pending/running/success/failed/cancelled/timeout/interrupted), error_message TEXT
  - Worker：worker_id, last_heartbeat_time, priority
  - A2A：caller_agent_id, caller_run_id, a2a_session_id, a2a_wait_mode
  - 计量：input_tokens, output_tokens, total_tokens, duration_ms
  - 时间戳：created_at, updated_at, started_at, completed_at
- [x] 1.2 索引（按 D8 §8.4.1 设计）：
  - `ix_runs_fetch (priority DESC, created_at) WHERE status = 'pending'`
  - `ix_runs_heartbeat (last_heartbeat_time) WHERE status = 'running'`
  - `ix_runs_thread (thread_id, created_at DESC)`
  - `ix_runs_assistant (assistant_id, created_at DESC)`
  - `ix_runs_caller (caller_run_id) WHERE caller_run_id IS NOT NULL`
  - `ix_runs_a2a_session (a2a_session_id) WHERE a2a_session_id IS NOT NULL`
  - `ix_runs_eval ((metadata_json->>'eval')) WHERE metadata_json ? 'eval'`

## 2. threads_meta 表

- [x] 2.1 含字段：thread_id PK, assistant_id, user_id, uid, thread_type CHECK in (user/a2a_session/channel/eval/sandbox), parent_agent_id, title, metadata_json JSONB, created/updated/last_run_at
- [x] 2.2 索引：
  - `ix_threads_assistant (assistant_id, last_run_at DESC)`
  - `ix_threads_user (user_id, last_run_at DESC) WHERE user_id IS NOT NULL`
  - `ix_threads_uid (uid, last_run_at DESC) WHERE uid IS NOT NULL`
  - `ix_threads_type (thread_type) WHERE thread_type != 'user'`

## 3. run_events 表

- [x] 3.1 含字段：id BIGSERIAL PK, run_id, thread_id, event_type, payload JSONB, seq BIGINT, created_at
- [x] 3.2 event_type CHECK in (token/thinking/tool_call/tool_result/error/end/interrupt/resume/quota_warn)
- [x] 3.3 索引：`ix_run_events_run (run_id, seq)`, `ix_run_events_thread (thread_id, created_at DESC)`
- [x] 3.4 不加 run_id FK（避免 runs 删除时阻塞，由业务负责一致性）

## 4. feedback 表

- [x] 4.1 含字段：id BIGSERIAL PK, run_id, thread_id, assistant_id, rating SMALLINT, comment TEXT, tags JSONB, user_id, uid, created_at
- [x] 4.2 rating CHECK in (-1, 0, 1) OR 1-5（选 1-5 整数语义）
- [x] 4.3 索引：`ix_feedback_run (run_id)`, `ix_feedback_assistant (assistant_id, created_at DESC)`

## 5. run_approvals 表（HITL）

- [x] 5.1 含字段：id BIGSERIAL PK, run_id, thread_id, tool_name, tool_input JSONB, status CHECK in (pending/approved/rejected/modified), approver_uid, approver_source, modified_input JSONB, comment, requested_at, resolved_at, agent_id
- [x] 5.2 索引：
  - `ix_approvals_run (run_id)`
  - `ix_approvals_agent (agent_id, requested_at DESC)`
  - `ix_approvals_uid (approver_uid, requested_at DESC)`
  - `ix_approvals_pending (status) WHERE status = 'pending'`

## 6. thread_data 表

- [x] 6.1 含字段：thread_id PK, uid, workspace_files JSONB, uploaded_files JSONB, output_files JSONB, created/updated_at
- [x] 6.2 索引：`ix_thread_data_uid (uid)`

## 7. company_config 表

- [x] 7.1 含字段：config_key VARCHAR(128) PK, config_value JSONB NOT NULL, description TEXT, updated_at, updated_by
- [x] 7.2 种子数据 INSERT：
  - `default_model`：null（待 model-management proposal 填充）
  - `max_concurrent_subagents`：3
  - `memory_retention_days`：90
  - `session_idle_timeout_hours`：24
  - `agent_delete_retention_days`：30

## 8. down.sql

- [x] 8.1 反向 DROP：company_config, thread_data, run_approvals, feedback, run_events, threads_meta, runs

## 9. 测试

- [x] 9.1 `test/migrations/runs_test.go`：up/down 可逆 + CHECK 生效 + 索引存在
- [x] 9.2 测试 Advisory Lock 抢任务 SQL（按 D5 §5.4）能正常运行（mock 用例）

## 10. 文档

- [x] 10.1 更新 docs/operations.md：列出 runtime 表，标注与 hermes-agent 的差异
