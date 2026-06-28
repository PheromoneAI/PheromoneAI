## ADDED Requirements

### Requirement: eval_templates 表

系统 SHALL 创建 `eval_templates` 表存储评估模板，含平台预置（`source='builtin'`）和用户自定义（`source='user'` / `'organization'`）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_templates`：
  - `template_id VARCHAR(64) PRIMARY KEY`
  - `name VARCHAR(128) NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `category VARCHAR(64) NOT NULL`
  - `source VARCHAR(16) NOT NULL DEFAULT 'builtin'`
  - `created_by VARCHAR(64)`
  - `created_at`、`updated_at`
  - `scenario_json JSONB NOT NULL`
  - `usage_count INTEGER DEFAULT 0 NOT NULL`
  - `deleted_at TIMESTAMPTZ`
- **AND** CHECK `source IN ('builtin','user','organization')`
- **AND** 索引 `ix_eval_templates_category (category) WHERE deleted_at IS NULL` 和 `ix_eval_templates_source (source, created_by) WHERE deleted_at IS NULL`

### Requirement: eval_scenarios 表

系统 SHALL 创建 `eval_scenarios` 表，含 `steps_json` 和 `var_sets` JSONB 字段（测试用例与步骤内嵌不拆表）。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_scenarios`：
  - `scenario_id VARCHAR(64) PRIMARY KEY`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `name VARCHAR(128) NOT NULL`
  - `description TEXT DEFAULT '' NOT NULL`
  - `template_id VARCHAR(64)`（不加 FK，模板可独立删除）
  - `eval_config JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `var_sets JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `steps_json JSONB NOT NULL`
  - `created_by VARCHAR(64) NOT NULL`
  - `created_at`、`updated_at`、`deleted_at`
- **AND** 索引 `ix_eval_scenarios_agent (agent_id) WHERE deleted_at IS NULL` 和 `ix_eval_scenarios_created_by (created_by)`

### Requirement: eval_runs 表

系统 SHALL 创建 `eval_runs` 表记录一次评估运行的快照配置与聚合结果。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_runs`：
  - `eval_run_id VARCHAR(64) PRIMARY KEY`
  - `scenario_id VARCHAR(64) NOT NULL REFERENCES eval_scenarios(scenario_id) ON DELETE CASCADE`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `snapshot_config JSONB NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - 统计字段：`total_test_cases`、`passed_test_cases`、`failed_test_cases`、`error_test_cases`、`total_steps`、`passed_steps`、`failed_steps`、`total_tokens INTEGER DEFAULT 0`、`total_duration_ms BIGINT DEFAULT 0`、`avg_latency_ms FLOAT DEFAULT 0`
  - `production_run_ids JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `started_at`、`completed_at`、`created_by`、`created_at`
- **AND** CHECK `status IN ('pending','running','completed','failed','cancelled')`
- **AND** 索引：`ix_eval_runs_scenario (scenario_id, created_at DESC)`、`ix_eval_runs_agent (agent_id, created_at DESC)`、`ix_eval_runs_status (status) WHERE status IN ('pending','running')`

### Requirement: eval_run_results 表

系统 SHALL 创建 `eval_run_results` 表，每个测试用例对应一行。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_run_results`：
  - `result_id VARCHAR(64) PRIMARY KEY`
  - `eval_run_id VARCHAR(64) NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE`
  - `test_index INTEGER NOT NULL`
  - `input_vars JSONB NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - 统计字段：total_steps / passed_steps / failed_steps / total_tokens / duration_ms
  - `thread_id VARCHAR(64)`、`started_at`、`completed_at`
  - UNIQUE `(eval_run_id, test_index)`
- **AND** CHECK `status IN ('pending','running','passed','failed','error')`
- **AND** 索引 `ix_eval_run_results_run (eval_run_id)`

### Requirement: eval_step_results 表

系统 SHALL 创建 `eval_step_results` 表，每个步骤对应一行，断言结果以 JSONB 形式存储。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_step_results`：
  - `step_result_id VARCHAR(64) PRIMARY KEY`
  - `result_id VARCHAR(64) NOT NULL REFERENCES eval_run_results(result_id) ON DELETE CASCADE`
  - `step_order INTEGER NOT NULL`
  - `step_description TEXT DEFAULT '' NOT NULL`
  - `user_message TEXT DEFAULT '' NOT NULL`
  - `tool_calls_json JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `ai_output TEXT DEFAULT '' NOT NULL`
  - Token 字段：input_tokens / output_tokens / total_tokens / latency_ms
  - `llm_judge_scores JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `assertion_results JSONB DEFAULT '[]'::jsonb NOT NULL`
  - `status VARCHAR(16) NOT NULL DEFAULT 'pending'`
  - `error_message TEXT`、`started_at`、`completed_at`
  - UNIQUE `(result_id, step_order)`
- **AND** CHECK `status IN ('pending','running','passed','failed','error')`
- **AND** 索引 `ix_eval_step_results_result (result_id)`

### Requirement: eval_share_links 表

系统 SHALL 创建 `eval_share_links` 表存储无登录分享链接，含过期时间与可选密码保护。

#### Scenario: 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `eval_share_links`：
  - `share_token VARCHAR(64) PRIMARY KEY`
  - `eval_run_id VARCHAR(64) NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE`
  - `created_by VARCHAR(64) NOT NULL`
  - `created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL`
  - `expires_at TIMESTAMPTZ NOT NULL`
  - `access_count INTEGER DEFAULT 0 NOT NULL`
  - `last_accessed_at TIMESTAMPTZ`
  - `require_password BOOLEAN DEFAULT FALSE NOT NULL`
  - `password_hash VARCHAR(128)`
- **AND** 索引 `ix_eval_share_expires (expires_at)` 和 `ix_eval_share_run (eval_run_id)`

### Requirement: 评估模板种子

系统 SHALL 通过种子迁移 `0007_seed_eval_templates.up.sql` 预置至少 3 个 builtin 模板。

#### Scenario: 种子数据

- **WHEN** 迁移执行
- **THEN** `eval_templates` 表至少含：
  - `template_id='tpl-builtin-happy-path'`、name='内容改写全流程'、source='builtin'
  - `template_id='tpl-builtin-boundary'`、name='边界拒绝测试'、source='builtin'
  - `template_id='tpl-builtin-retry'`、name='敏感词自动重试'、source='builtin'
- **AND** 每条 `scenario_json` 含合法的 steps 数组（含 assertions）

### Requirement: platform_channels 与 channel_routes 占位表

系统 SHALL 创建 v0.2 IM 渠道用的 `platform_channels` 和 `channel_routes` 占位表，v0.1 不读不写。

#### Scenario: platform_channels 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `platform_channels`：
  - `channel_type VARCHAR(32) PRIMARY KEY`
  - `credential_json JSONB NOT NULL`
  - `enabled BOOLEAN DEFAULT TRUE NOT NULL`
  - `created_at`、`updated_at`
- **AND** 表注释 "v0.2 reserved, do not insert in v0.1"

#### Scenario: channel_routes 表结构

- **WHEN** 迁移执行
- **THEN** SHALL 创建 `channel_routes`：
  - `id BIGSERIAL PRIMARY KEY`
  - `agent_id VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE`
  - `channel_type VARCHAR(32) NOT NULL REFERENCES platform_channels(channel_type)`
  - `route_key VARCHAR(256) NOT NULL`
  - `route_config JSONB DEFAULT '{}'::jsonb NOT NULL`
  - `is_default BOOLEAN DEFAULT FALSE NOT NULL`
  - `created_at`
  - UNIQUE `(channel_type, route_key)`
- **AND** 索引 `ix_routes_agent (agent_id)`

### Requirement: 迁移 0006/0007 可逆

系统 SHALL 提供 `0006_eval_and_channels.down.sql` 和 `0007_seed_eval_templates.down.sql` 反向操作。

#### Scenario: 反向迁移

- **WHEN** 执行 `migrate down 2`
- **THEN** 0007 down：DELETE 三条种子模板
- **AND** 0006 down：DROP TABLE channel_routes, platform_channels, eval_share_links, eval_step_results, eval_run_results, eval_runs, eval_scenarios, eval_templates
- **AND** 不破坏 0005 及之前的表

### Requirement: 集成测试覆盖（0006/0007）

系统 SHALL 通过 `test/migrations/eval_test.go` 验证本批迁移。

#### Scenario: 测试要点

- **WHEN** 集成测试运行
- **THEN** 验证：
  - 完整 up + down 可逆
  - CHECK 约束生效（status、source）
  - CASCADE 行为（删除 eval_run 触发 eval_run_results 和 eval_step_results 级联清理）
  - 预置 3 个模板存在
