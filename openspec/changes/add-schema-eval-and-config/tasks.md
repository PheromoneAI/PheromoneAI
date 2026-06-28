# Tasks

## 1. 评估配置表

- [ ] 1.1 `eval_templates`：template_id PK, name, description, category, source CHECK in (builtin/user/organization), created_by, scenario_json JSONB, usage_count, timestamps, deleted_at
- [ ] 1.2 索引：`ix_eval_templates_category (category) WHERE deleted_at IS NULL`, `ix_eval_templates_source (source, created_by) WHERE deleted_at IS NULL`
- [ ] 1.3 `eval_scenarios`：scenario_id PK, agent_id FK CASCADE, name, description, template_id, eval_config JSONB, var_sets JSONB DEFAULT '[]', steps_json JSONB NOT NULL, created_by, timestamps, deleted_at
- [ ] 1.4 索引：`ix_eval_scenarios_agent (agent_id) WHERE deleted_at IS NULL`, `ix_eval_scenarios_created_by (created_by)`

## 2. 评估运行表

- [ ] 2.1 `eval_runs`：eval_run_id PK, scenario_id FK CASCADE, agent_id FK CASCADE, snapshot_config JSONB, status CHECK in (pending/running/completed/failed/cancelled), 各统计字段, production_run_ids JSONB DEFAULT '[]', started_at, completed_at, created_by, created_at
- [ ] 2.2 索引：`ix_eval_runs_scenario`, `ix_eval_runs_agent`, `ix_eval_runs_status WHERE status IN (pending,running)`

## 3. 评估结果表

- [ ] 3.1 `eval_run_results`：result_id PK, eval_run_id FK CASCADE, test_index INTEGER, input_vars JSONB, status CHECK in (pending/running/passed/failed/error), 统计字段, thread_id, started/completed_at, UNIQUE(eval_run_id, test_index)
- [ ] 3.2 索引：`ix_eval_run_results_run (eval_run_id)`
- [ ] 3.3 `eval_step_results`：step_result_id PK, result_id FK CASCADE, step_order INTEGER, step_description, user_message, tool_calls_json JSONB DEFAULT '[]', ai_output TEXT, input_tokens, output_tokens, total_tokens, latency_ms, llm_judge_scores JSONB, assertion_results JSONB DEFAULT '[]', status CHECK in (pending/running/passed/failed/error), error_message, started/completed_at, UNIQUE(result_id, step_order)
- [ ] 3.4 索引：`ix_eval_step_results_result (result_id)`

## 4. 评估分享链接

- [ ] 4.1 `eval_share_links`：share_token VARCHAR(64) PK, eval_run_id FK CASCADE, created_by, created_at, expires_at NOT NULL, access_count, last_accessed_at, require_password, password_hash
- [ ] 4.2 索引：`ix_eval_share_expires (expires_at)`, `ix_eval_share_run (eval_run_id)`

## 5. 渠道占位表

- [ ] 5.1 `platform_channels`：channel_type VARCHAR(32) PK, credential_json JSONB NOT NULL, enabled, timestamps
- [ ] 5.2 `channel_routes`：id BIGSERIAL PK, agent_id FK CASCADE, channel_type FK platform_channels, route_key, route_config JSONB, is_default, created_at, UNIQUE(channel_type, route_key)
- [ ] 5.3 索引：`ix_routes_agent (agent_id)`
- [ ] 5.4 表注释：「v0.2 IM 渠道用，v0.1 不写入」

## 6. 评估模板种子

- [ ] 6.1 `migrations/0007_seed_eval_templates.up.sql`：INSERT 三个预置模板（参考 R3 §3.9）：
  - `tpl-builtin-happy-path` — 内容改写全流程
  - `tpl-builtin-boundary` — 边界拒绝测试
  - `tpl-builtin-retry` — 敏感词自动重试
- [ ] 6.2 `0007_seed_eval_templates.down.sql`：DELETE 这三条

## 7. down.sql

- [ ] 7.1 反向 DROP：channel_routes, platform_channels, eval_share_links, eval_step_results, eval_run_results, eval_runs, eval_scenarios, eval_templates

## 8. 测试

- [ ] 8.1 `test/migrations/eval_test.go`：up/down 可逆 + 种子模板存在 + CHECK 约束生效

## 9. 文档

- [ ] 9.1 docs/operations.md：列出评估表与种子模板
