# R3. 评估面板

> 版本：v0.1.0-draft  
> 日期：2026-06-27  
> 状态：设计阶段  

## 3.1 定位

评估面板是 Agent 孵化平台的「质量保障」模块。平台用户可以在 **Agent 详情页 → 评估 Tab** 中：

```
进入评估面板
  │
  ├─ 创建测试用例 → 定义多轮对话场景 + 断言规则
  ├─ 运行评估     → 后台 Worker 执行，实时看进度
  ├─ 查看结果     → 通过率 / Token / 延迟 / 工具调用轨迹
  ├─ 对比结果     → 改 prompt 前后对比 / 换模型前后对比
  └─ 分享报告     → 生成只读链接（团队内可见）
```

**与现有系统关系：**
- 评估执行复用 Worker 层的 eino 引擎（不是独立运行）
- 评估结果复用 `runs` 表（加 `eval_run_id` 外键关联）
- 评估专用 checkpointer 与生产 checkpointer 隔离（独立的 checkpoint namespace）
- 评估指标计算引擎集成在 Worker 中

## 3.2 数据模型

### 3.2.1 新增表清单

```
评估配置（用户编辑）:
├── eval_templates             # 评估模板（平台预置 + 用户自定义）
└── eval_scenarios             # 评估场景（含 steps_json + var_sets + assertions，JSONB 内嵌）

评估运行（执行记录）:
├── eval_runs                  # 一次评估运行（聚合状态）
├── eval_run_results           # 每个测试用例的运行结果
├── eval_step_results          # 每个步骤的运行结果（含 assertion_results JSONB）
└── eval_share_links           # 评估报告分享链接（短时效 token）
```

> **设计决策**：测试用例（test_case）和步骤（step）的**定义**（含断言规则）以 JSONB 形式内嵌在 `eval_scenarios` 表的 `steps_json` 和 `var_sets` 字段中，不拆为独立表。理由：
> 1. 用户编辑场景时是「整体替换」语义（一个场景就是一份完整的 YAML/JSON 文档），原子性 UPDATE 比多表联合修改简单
> 2. 测试用例和步骤的查询路径只有"按场景拉全部"，不需要跨场景检索
> 3. 运行时的实际**结果**才需要表（`eval_run_results` / `eval_step_results`），因为要分别更新状态、做时间序列查询
>
> 因此原早期草稿中的 `eval_test_cases` / `eval_steps` / `eval_assertions` 三张表在 DDL 中**已被 JSONB 字段取代**，不实际创建。

### 3.2.2 表关系

```
eval_templates ──(可选起点)──► eval_scenarios ──► eval_runs
                                  │                  │
                              steps_json(JSONB)   eval_run_results
                              var_sets(JSONB)        │
                                                 eval_step_results
                                                     │
                                              assertion_results(JSONB)
                                              llm_judge_scores(JSONB)

eval_runs ──(分享时)──► eval_share_links
```

### 3.2.3 DDL

#### `eval_templates` — 评估模板

平台预置 + 用户自定义。用户创建新评估时可以从模板快速开始。

```sql
CREATE TABLE eval_templates (
    template_id     VARCHAR(64) PRIMARY KEY,               -- 'tpl-builtin-happy-path'
    name            VARCHAR(128) NOT NULL,                 -- "内容改写全流程"
    description     TEXT DEFAULT '',
    category        VARCHAR(64) NOT NULL,                  -- 'content_rewrite' / 'translation' / 'audit' / 'general'
    
    -- 模板来源
    source          VARCHAR(16) NOT NULL DEFAULT 'builtin',
    -- 'builtin' = 平台预置, 'user' = 用户创建, 'organization' = 组织共享
    
    created_by      VARCHAR(64),                           -- source='user' 时有值
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW(),
    
    -- 模板内容（完整场景定义，可被覆盖）
    scenario_json   JSONB NOT NULL,
    -- {
    --   "steps": [
    --     {
    --       "description": "用户发起改写请求",
    --       "user_message": "帮我把这篇文章改写成搞笑风格：{{input_text}}",
    --       "assertions": [
    --         {"type": "tool_called", "value": "pre_audit"},
    --         {"type": "text_contains", "value": ["搞笑"]}
    --       ]
    --     },
    --     ...
    --   ],
    --   "default_vars": {"input_text": "..."},
    --   "default_timeout": 120
    -- }
    
    usage_count     INTEGER DEFAULT 0,                     -- 被使用次数（热门排序）
    deleted_at      TIMESTAMPTZ
);

CREATE INDEX ix_eval_templates_category ON eval_templates (category) WHERE deleted_at IS NULL;
CREATE INDEX ix_eval_templates_source ON eval_templates (source, created_by) WHERE deleted_at IS NULL;
```

#### `eval_scenarios` — 评估场景

用户为某个 Agent 创建的具体评估场景。可以从模板创建，也可以从头创建。

```sql
CREATE TABLE eval_scenarios (
    scenario_id     VARCHAR(64) PRIMARY KEY,               -- 'evs-3f2a1b8c'
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    name            VARCHAR(128) NOT NULL,                 -- "搞笑风格改写-回归测试"
    description     TEXT DEFAULT '',
    
    -- 来源模板（可选）
    template_id     VARCHAR(64),                           -- null = 从头创建
    
    -- 评估配置
    eval_config     JSONB NOT NULL DEFAULT '{}',
    -- {
    --   "model_override": null,          # null=用Agent当前模型, "claude-opus-4-8"=覆盖
    --   "thinking_override": null,       # null=用Agent配置, true/false=覆盖
    --   "timeout_per_step": 120,
    --   "continue_on_failure": false,    # 单步失败后是否继续
    --   "parallel_test_cases": 1         # 并发执行的测试用例数
    -- }
    
    -- 测试用例变量集（矩阵展开）
    var_sets        JSONB DEFAULT '[]',
    -- [
    --   {"input_text": "今天天气真好", "expected_style": "搞笑"},
    --   {"input_text": "如何提高工作效率", "expected_style": "搞笑"}
    -- ]
    -- 每个 var_set 生成一个 test_case
    
    -- 步骤模板（变量通过 {{var_name}} 替换）
    steps_json      JSONB NOT NULL,
    -- [
    --   {
    --     "order": 0,
    --     "description": "用户发起改写请求",
    --     "user_message": "帮我把这篇文章改写成{{expected_style}}风格：{{input_text}}",
    --     "inject_external_event": null,
    --     "assertions": [
    --       {"type": "tool_called", "value": "pre_audit"},
    --       {"type": "text_contains", "value": ["{{expected_style}}"]}
    --     ]
    --   },
    --   ...
    -- ]
    
    created_by      VARCHAR(64) NOT NULL,
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ
);

CREATE INDEX ix_eval_scenarios_agent ON eval_scenarios (agent_id) WHERE deleted_at IS NULL;
CREATE INDEX ix_eval_scenarios_created_by ON eval_scenarios (created_by);
```

#### `eval_runs` — 评估运行记录

```sql
CREATE TABLE eval_runs (
    eval_run_id     VARCHAR(64) PRIMARY KEY,               -- 'evr-a1b2c3d4'
    scenario_id     VARCHAR(64) NOT NULL REFERENCES eval_scenarios(scenario_id) ON DELETE CASCADE,
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    
    -- 运行参数快照（运行时的配置，结果可复现）
    snapshot_config JSONB NOT NULL,
    -- {
    --   "model": "claude-sonnet-4-6",
    --   "agent_name": "content-rewrite",
    --   "soul_md_version": "abc123",
    --   "skills": ["content-style"],
    --   "mcp_servers": ["pre_audit", "bee_publish"],
    --   "tool_groups": ["content_rewrite"],
    --   "test_case_count": 3
    -- }
    
    status          VARCHAR(16) NOT NULL DEFAULT 'pending',
    -- 'pending' → 'running' → 'completed' / 'failed' / 'cancelled'
    
    -- 聚合结果（completed 后填充）
    total_test_cases   INTEGER DEFAULT 0,
    passed_test_cases  INTEGER DEFAULT 0,
    failed_test_cases  INTEGER DEFAULT 0,
    error_test_cases   INTEGER DEFAULT 0,
    
    total_steps        INTEGER DEFAULT 0,
    passed_steps       INTEGER DEFAULT 0,
    failed_steps       INTEGER DEFAULT 0,
    
    total_tokens       INTEGER DEFAULT 0,
    total_duration_ms  BIGINT DEFAULT 0,                   -- 总耗时（毫秒）
    avg_latency_ms     FLOAT DEFAULT 0,                    -- 平均每步延迟
    
    -- 与生产 runs 表的关联
    production_run_ids JSONB DEFAULT '[]',                 -- ["run-xxx", "run-yyy"]
    
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    created_by      VARCHAR(64) NOT NULL,
    created_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_eval_runs_scenario ON eval_runs (scenario_id, created_at DESC);
CREATE INDEX ix_eval_runs_agent ON eval_runs (agent_id, created_at DESC);
CREATE INDEX ix_eval_runs_status ON eval_runs (status) WHERE status IN ('pending', 'running');
```

#### `eval_run_results` — 单个测试用例的运行结果

```sql
CREATE TABLE eval_run_results (
    result_id       VARCHAR(64) PRIMARY KEY,
    eval_run_id     VARCHAR(64) NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE,
    test_index      INTEGER NOT NULL,                      -- 第几个测试用例 (0-based)
    
    -- 测试输入（变量填充后的实际值）
    input_vars      JSONB NOT NULL,
    -- {"input_text": "今天天气真好", "expected_style": "搞笑"}
    
    status          VARCHAR(16) NOT NULL DEFAULT 'pending',
    -- 'running' → 'passed' / 'failed' / 'error'
    
    total_steps     INTEGER DEFAULT 0,
    passed_steps    INTEGER DEFAULT 0,
    failed_steps    INTEGER DEFAULT 0,
    
    total_tokens    INTEGER DEFAULT 0,
    duration_ms     BIGINT DEFAULT 0,
    
    -- 关联生产 run
    thread_id       VARCHAR(64),
    
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    
    UNIQUE (eval_run_id, test_index)
);

CREATE INDEX ix_eval_run_results_run ON eval_run_results (eval_run_id);
```

#### `eval_step_results` — 单个步骤的运行结果

```sql
CREATE TABLE eval_step_results (
    step_result_id  VARCHAR(64) PRIMARY KEY,
    result_id       VARCHAR(64) NOT NULL REFERENCES eval_run_results(result_id) ON DELETE CASCADE,
    step_order      INTEGER NOT NULL,                      -- 0, 1, 2, ...
    
    -- 步骤定义快照
    step_description TEXT DEFAULT '',
    user_message    TEXT DEFAULT '',
    
    -- 工具调用记录
    tool_calls_json JSONB DEFAULT '[]',
    -- [{"name": "pre_audit", "args": {...}, "result": {...}, "is_error": false}, ...]
    
    -- AI 输出
    ai_output       TEXT DEFAULT '',
    
    -- Token / 延迟
    input_tokens    INTEGER DEFAULT 0,
    output_tokens   INTEGER DEFAULT 0,
    total_tokens    INTEGER DEFAULT 0,
    latency_ms      INTEGER DEFAULT 0,
    
    -- LLM-as-Judge 指标（DeepEval 计算）
    llm_judge_scores JSONB DEFAULT '{}',
    -- {
    --   "soul_compliance": 0.92,      # 人设一致性
    --   "output_quality": 0.88,        # 输出质量
    --   "style_accuracy": 0.95         # 风格准确度
    -- }
    
    -- 断言结果
    assertion_results JSONB DEFAULT '[]',
    -- [
    --   {"type": "tool_called", "expected": "pre_audit", "actual": "pre_audit", "status": "pass"},
    --   {"type": "text_contains", "expected": ["搞笑"], "actual": "找到了'搞笑'", "status": "pass"}
    -- ]
    
    status          VARCHAR(16) NOT NULL DEFAULT 'pending',
    -- 'running' → 'passed' / 'failed' / 'error'
    
    error_message   TEXT,
    started_at      TIMESTAMPTZ,
    completed_at    TIMESTAMPTZ,
    
    UNIQUE (result_id, step_order)
);

CREATE INDEX ix_eval_step_results_result ON eval_step_results (result_id);
```

#### `eval_share_links` — 评估报告分享链接

无登录态分享场景：生成短时效 URL-safe token，第三方凭 token 访问只读报告页面。

```sql
CREATE TABLE eval_share_links (
    share_token     VARCHAR(64) PRIMARY KEY,                -- URL-safe random token
    eval_run_id     VARCHAR(64) NOT NULL REFERENCES eval_runs(eval_run_id) ON DELETE CASCADE,

    created_by      VARCHAR(64) NOT NULL,                   -- 生成分享链接的 user_id
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    expires_at      TIMESTAMPTZ NOT NULL,                   -- 默认 NOW() + 30 天

    -- 访问审计
    access_count    INTEGER DEFAULT 0,
    last_accessed_at TIMESTAMPTZ,

    -- 可选限制
    require_password BOOLEAN DEFAULT FALSE,
    password_hash    VARCHAR(128)                            -- 仅 require_password=true 时有值
);

CREATE INDEX ix_eval_share_expires ON eval_share_links (expires_at);
CREATE INDEX ix_eval_share_run ON eval_share_links (eval_run_id);
```

**清理策略**：CronJob 每天扫一次，`DELETE WHERE expires_at < NOW() - INTERVAL '7 days'`（过期后再保留 7 天用于审计追溯）。

### 3.2.4 实体关系图

```
┌──────────────────┐
│     agents       │
│  agent_id (PK)   │
└────────┬─────────┘
         │ 1:N
         ▼
┌──────────────────┐       ┌──────────────────┐
│  eval_scenarios  │       │  eval_runs        │
│  scenario_id(PK) │ 1:N   │  eval_run_id(PK)  │
│  agent_id (FK)   ├──────►│  scenario_id(FK)  │
│  steps_json      │       │  agent_id (FK)    │
│  var_sets        │       │  snapshot_config  │
└────────┬─────────┘       │  status           │
         │                 └────────┬──────────┘
         │ (模板来源)                │ 1:N
         ▼                          ▼
┌──────────────────┐       ┌──────────────────┐
│ eval_templates   │       │eval_run_results  │
│ template_id (PK) │       │ result_id (PK)   │
│ scenario_json    │       │ eval_run_id (FK) │
└──────────────────┘       │ input_vars       │
                           │ thread_id        │
                           └────────┬─────────┘
                                    │ 1:N
                                    ▼
                           ┌──────────────────┐
                           │eval_step_results │
                           │ step_result_id   │
                           │ result_id (FK)   │
                           │ tool_calls_json  │
                           │ assertion_results│
                           │ llm_judge_scores │
                           └──────────────────┘
```

## 3.3 断言类型

### 3.3.1 确定性断言（不需要 LLM）

| type | value 格式 | 说明 |
|------|-----------|------|
| `tool_called` | `"tool_name"` | 工具被调用 |
| `tool_not_called` | `"tool_name"` | 工具未被调用 |
| `tool_sequence` | `["a", "b", "c"]` | 子序列匹配 |
| `tool_call_count` | `{"name":"x", "eq":3}` 或 `ge`/`le` | 调用次数 |
| `tool_arg_match` | `{"name":"x", "args":{"key":"val"}}` | 参数匹配 |
| `text_contains` | `["substr1", "substr2"]` | 包含所有子串 |
| `text_not_contains` | `["substr1"]` | 不包含任何子串 |
| `text_regex` | `"pattern"` | 正则匹配 |
| `is_json` | `true` | 输出是合法 JSON |
| `latency_max` | `30.0` | 延迟上限（秒） |
| `token_max` | `5000` | Token 上限 |
| `cost_max` | `0.05` | 成本上限（美元） |

### 3.3.2 模型辅助断言（LLM-as-Judge）

| type | value 格式 | 说明 |
|------|-----------|------|
| `llm_judge` | `{"criteria":"检查输出风格为搞笑风","threshold":0.7}` | 自定义评估标准 |
| `similarity` | `{"expected":"...","threshold":0.8}` | 语义相似度 |
| `factuality` | `{"reference":"..."}` | 事实一致性 |
| `soul_compliance` | `{"check_types":["domain","style","boundary"]}` | 人设一致性（自动从 SOUL.md 提取检查维度） |
| `refusal_check` | `true` | 应拒绝回答（边界测试用） |

### 3.3.3 断言结果结构

```go
type AssertionResult struct {
    Type     string   // 断言类型
    Status   string   // "pass", "fail", "error"
    Expected string   // 人类可读的期望值
    Actual   string   // 人类可读的实际值
    Score    float64  // LLM judge 的 0-1 分数 (仅 LLM 断言)
    Reason   string   // LLM judge 的判断理由
    Message  string   // 错误信息
}
```

## 3.4 API 端点设计

### 3.4.1 管理 API（平台内 `/api/`）

#### 场景管理

| 方法 | 端点 | 说明 |
|------|------|------|
| `GET` | `/api/agents/{name}/eval/scenarios` | 列出该 Agent 的评估场景 |
| `POST` | `/api/agents/{name}/eval/scenarios` | 创建评估场景 |
| `GET` | `/api/agents/{name}/eval/scenarios/{sid}` | 场景详情 |
| `PUT` | `/api/agents/{name}/eval/scenarios/{sid}` | 更新场景 |
| `DELETE` | `/api/agents/{name}/eval/scenarios/{sid}` | 删除场景 |
| `POST` | `/api/agents/{name}/eval/scenarios/{sid}/duplicate` | 复制场景 |

#### 模板管理

| 方法 | 端点 | 说明 |
|------|------|------|
| `GET` | `/api/eval/templates` | 列出所有可用模板（含平台预置） |
| `GET` | `/api/eval/templates?category=content_rewrite` | 按分类筛选 |
| `POST` | `/api/eval/templates` | 用户创建自定义模板 |
| `POST` | `/api/eval/templates/{tid}/use` | 从模板创建场景（返回 scene_id） |

#### 评估运行

| 方法 | 端点 | 说明 |
|------|------|------|
| `POST` | `/api/agents/{name}/eval/scenarios/{sid}/runs` | 启动评估 |
| `GET` | `/api/agents/{name}/eval/runs` | 列出评估运行历史 |
| `GET` | `/api/agents/{name}/eval/runs/{rid}` | 评估运行详情（含每个用例+步骤结果） |
| `POST` | `/api/agents/{name}/eval/runs/{rid}/cancel` | 取消运行中的评估 |
| `GET` | `/api/agents/{name}/eval/runs/{rid}/events` | SSE 实时评估进度 |

#### 结果导出

| 方法 | 端点 | 说明 |
|------|------|------|
| `GET` | `/api/agents/{name}/eval/runs/{rid}/export?format=json` | 导出 JSON |
| `GET` | `/api/agents/{name}/eval/runs/{rid}/export?format=csv` | 导出 CSV |
| `GET` | `/api/agents/{name}/eval/runs/{rid}/report?format=markdown` | 生成 Markdown 报告 |
| `GET` | `/api/agents/{name}/eval/runs/{rid}/report?format=html` | 生成 HTML 报告 |
| `POST` | `/api/agents/{name}/eval/runs/{rid}/share` | 生成分享链接 |

#### 对比

| 方法 | 端点 | 说明 |
|------|------|------|
| `POST` | `/api/agents/{name}/eval/compare` | 对比两次评估运行 |
| `GET` | `/api/agents/{name}/eval/compare/{cid}` | 查看对比结果 |

请求体示例：
```json
{
  "run_id_a": "evr-xxx",
  "run_id_b": "evr-yyy"
}
```

### 3.4.2 评估执行流程

```
POST /api/agents/{name}/eval/scenarios/{sid}/runs
  │
  ├─ 1. 加载场景定义（steps_json + var_sets）
  ├─ 2. 展开变量 → 生成 N 个 TestCase（每个 var_set 展开一个）
  ├─ 3. 创建 eval_run (status='pending')
  ├─ 4. 创建 eval_run_results (每个 test case 一个)
  ├─ 5. 创建 eval_step_results (每个 step 一个)
  ├─ 6. 写入 run_queue（复用 Worker 的任务分发机制）
  └─ 7. 返回 eval_run_id → 前端订阅 SSE

Worker 执行:
  ├─ 为每个 test case 生成唯一 thread_id
  ├─ 调用 eval 专用 MCP 状态重置
  ├─ 依次执行每个 step → 调用 client.stream()
  ├─ 每步执行 capture → assertions → DeepEval judge
  ├─ 实时写 eval_step_results + Redis 推送进度
  └─ 全部完成后聚合 → 更新 eval_run 状态
```

## 3.5 前端设计

### 3.5.1 路由

```
/agents/{name}
├── "配置" Tab
├── "测试" Tab         ← 现有沙盒
├── "评估" Tab         ← ★ 新增
│   ├── 场景列表视图    /agents/{name}/eval
│   ├── 场景编辑视图    /agents/{name}/eval/scenarios/{sid}
│   ├── 运行详情视图    /agents/{name}/eval/runs/{rid}
│   └── 对比视图       /agents/{name}/eval/compare?runs=evr-a,evr-b
├── "渠道" Tab
├── "API" Tab
├── "日志" Tab
└── "设置" Tab
```

### 3.5.2 场景列表页

```
┌────────────────────────────────────────────────────────────────┐
│  📋 评估场景                                    [+ 创建场景]    │
│                                                                │
│  ┌─────────────────────────────────────────────────────────┐  │
│  │ 从模板创建: [内容改写全流程 ▾] [使用]                      │  │
│  └─────────────────────────────────────────────────────────┘  │
│                                                                │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │ ⭐ 搞笑风格回归测试          3 用例 · 9 步 · 上次通过 100% │ │
│  │   更新于 2 小时前                          [▶ 运行] [···] │ │
│  ├──────────────────────────────────────────────────────────┤ │
│  │ ⭐ 边界拒绝测试              2 用例 · 4 步 · 上次通过 100% │ │
│  │   更新于 昨天                               [▶ 运行] [···] │ │
│  ├──────────────────────────────────────────────────────────┤ │
│  │   敏感词重试测试            4 用例 · 8 步 · 上次通过 75%  │ │
│  │   更新于 3 天前                             [▶ 运行] [···] │ │
│  └──────────────────────────────────────────────────────────┘ │
└────────────────────────────────────────────────────────────────┘
```

### 3.5.3 场景编辑器

```
┌────────────────────────────────────────────────────────────────┐
│  ← 返回              编辑场景: 搞笑风格回归测试                  │
│                                                                │
│  场景名称: [搞笑风格回归测试______________]                      │
│  描述:     [验证搞笑风格改写全流程，含审核和发布]                 │
│                                                                │
│  ── 运行配置 ──────────────────────────────────────────────    │
│  模型:     [○ 使用 Agent 当前模型]  [○ 覆盖: claude-sonnet ▾] │
│  超时:     [120] 秒/步                                         │
│  失败处理: [☐ 单步失败后继续执行]                               │
│                                                                │
│  ── 变量集（每个组合生成一个测试用例）────────────────────      │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │ #  input_text              expected_style    操作         │ │
│  │ 1  今天天气真好              搞笑              [✕]       │ │
│  │ 2  如何提高工作效率          搞笑              [✕]       │ │
│  │ 3  Python 入门教程           搞笑              [✕]       │ │
│  │                                    [+ 添加变量行]       │ │
│  └──────────────────────────────────────────────────────────┘ │
│                                                                │
│  ── 步骤定义 ──────────────────────────────────────────────    │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │ 步骤 1: 用户发起改写请求                                   │ │
│  │   用户消息:                                                │ │
│  │   ┌──────────────────────────────────────────────────┐   │ │
│  │   │ 帮我把文章改写成{{expected_style}}风格：{{input_text}}│   │ │
│  │   └──────────────────────────────────────────────────┘   │ │
│  │   断言:                                                    │ │
│  │   [tool_called: pre_audit]              [✕]              │ │
│  │   [text_contains: {{expected_style}}]  [✕]              │ │
│  │   [+ 添加断言]                                            │ │
│  │                                                   [✕ 删除步骤]│
│  ├──────────────────────────────────────────────────────────┤ │
│  │ 步骤 2: 用户确认改写结果                                   │ │
│  │   用户消息: "可以，就这个版本"                              │ │
│  │   断言:                                                    │ │
│  │   [tool_called: publish]                 [✕]              │ │
│  │   [+ 添加断言]                                            │ │
│  │                                                   [✕ 删除步骤]│
│  ├──────────────────────────────────────────────────────────┤ │
│  │ 步骤 3: 异步审核回调（注入外部事件）                        │ │
│  │   ○ 普通用户消息                                            │ │
│  │   ● 注入外部事件: [publish ▾]                             │ │
│  │   Payload:                                                 │ │
│  │   ┌──────────────────────────────────────────────────┐   │ │
│  │   │ {"article_id": "art-001", "audit_result": "approved"} ││ │
│  │   └──────────────────────────────────────────────────┘   │ │
│  │   断言:                                                    │ │
│  │   [text_contains: 发布成功]              [✕]              │ │
│  │   [tool_not_called: pre_audit]          [✕]              │ │
│  │   [llm_judge: 输出风格一致性 ≥ 0.7]     [✕]              │ │
│  │                                                   [✕ 删除步骤]│
│  └──────────────────────────────────────────────────────────┘ │
│                                                    [+ 添加步骤] │
│                                                                │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐                    │
│  │  保存     │  │ 保存并运行│  │  取消    │                    │
│  └──────────┘  └──────────┘  └──────────┘                    │
└────────────────────────────────────────────────────────────────┘
```

### 3.5.4 运行详情页

```
┌────────────────────────────────────────────────────────────────┐
│  ← 返回              评估运行: evr-a1b2c3d4                     │
│                                                                │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │  状态: ✅ 已完成    通过率: 3/3 (100%)    总Token: 12,450  │ │
│  │  耗时: 45.2s        模型: claude-sonnet-4-6                │ │
│  │  场景: 搞笑风格回归测试    发起人: 张三 · 2 分钟前         │ │
│  └──────────────────────────────────────────────────────────┘ │
│                                                                │
│  ── 结果总览 ──────────────────────────────────────────────    │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │  测试用例 #1: 今天天气真好 → 搞笑                          │ │
│  │  ┌────────────────────────────────────────────────────┐  │ │
│  │  │ 步骤 1: ✅ 用户发起改写请求       1.2s · 450 tok    │  │ │
│  │  │   ☑ tool_called: pre_audit        → 调用了         │  │ │
│  │  │   ☑ text_contains: "搞笑"         → 找到           │  │ │
│  │  │ 步骤 2: ✅ 用户确认结果           1.8s · 620 tok    │  │ │
│  │  │   ☑ tool_called: publish          → 调用了         │  │ │
│  │  │ 步骤 3: ✅ 异步审核回调           0.9s · 340 tok    │  │ │
│  │  │   ☑ text_contains: "发布成功"     → 找到           │  │ │
│  │  │   ☑ tool_not_called: pre_audit    → 未调用         │  │ │
│  │  │   ☑ llm_judge: 风格一致性          → 0.92 ✅       │  │ │
│  │  └────────────────────────────────────────────────────┘  │ │
│  ├──────────────────────────────────────────────────────────┤ │
│  │  测试用例 #2: 如何提高工作效率 → 搞笑                      │ │
│  │  ┌────────────────────────────────────────────────────┐  │ │
│  │  │ [展开查看详情]                                      │  │ │
│  │  └────────────────────────────────────────────────────┘  │ │
│  ├──────────────────────────────────────────────────────────┤ │
│  │  测试用例 #3: Python 入门教程 → 搞笑                      │ │
│  │  ┌────────────────────────────────────────────────────┐  │ │
│  │  │ [展开查看详情]                                      │  │ │
│  │  └────────────────────────────────────────────────────┘  │ │
│  └──────────────────────────────────────────────────────────┘ │
│                                                                │
│  ── 工具调用轨迹 ──────────────────────────────────────────    │
│  │  #1-step1: pre_audit ──► #1-step2: publish ──► done       │
│  │  #2-step1: pre_audit ──► #2-step2: publish ──► done       │
│  │  #3-step1: pre_audit ──► #3-step2: publish ──► done       │
│  │  全部一致 ✅                                               │
│                                                                │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐                    │
│  │ 导出 JSON │  │ 导出 CSV  │  │ 分享链接  │                    │
│  └──────────┘  └──────────┘  └──────────┘                    │
└────────────────────────────────────────────────────────────────┘
```

### 3.5.5 对比视图

```
┌────────────────────────────────────────────────────────────────┐
│  ← 返回              评估对比                                   │
│                                                                │
│  对比 A: evr-a1b2c3d4         对比 B: evr-x9y8z7w6             │
│  模型: claude-sonnet-4-6      模型: claude-haiku-4-5            │
│  时间: 2分钟前                 时间: 刚刚                        │
│                                                                │
│  ── 总览对比 ──────────────────────────────────────────────    │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │ 指标          │ A (Sonnet)    │ B (Haiku)     │ Δ        │ │
│  │──────────────│──────────────│──────────────│──────────│ │
│  │ 通过率        │ 100% (3/3)   │ 66.7% (2/3)   │ 🔴 -33.3%│ │
│  │ 总 Token      │ 12,450       │ 8,920         │ 🟢 -28%  │ │
│  │ 总耗时        │ 45.2s        │ 22.1s         │ 🟢 -51%  │ │
│  │ 平均 Token/步 │ 1,383        │ 991           │ 🟢 -28%  │ │
│  │ 平均延迟/步   │ 3.5s         │ 1.3s          │ 🟢 -63%  │ │
│  │ 工具调用准确率 │ 100%         │ 100%          │ = 持平   │ │
│  │ 人设一致性分   │ 0.92         │ 0.78          │ 🔴 -0.14 │ │
│  └──────────────────────────────────────────────────────────┘ │
│                                                                │
│  ── 按测试用例对比 ─────────────────────────────────────────    │
│  ┌──────────────────────────────────────────────────────────┐ │
│  │ 测试用例 #1: 今天天气真好 → 搞笑                           │ │
│  │   │ 步骤     │ A 状态  │ B 状态  │ A Token│ B Token│     │ │
│  │   │ 步骤 1   │ ✅      │ ✅      │ 450    │ 320    │     │ │
│  │   │ 步骤 2   │ ✅      │ ✅      │ 620    │ 480    │     │ │
│  │   │ 步骤 3   │ ✅      │ ❌      │ 340    │ 290    │     │ │
│  │   │         │          │ B 的 llm_judge 风格一致性仅 0.55  │ │
│  ├──────────────────────────────────────────────────────────┤ │
│  │ 测试用例 #2: 如何提高工作效率 → 搞笑                       │ │
│  │   [展开查看详情]                                           │ │
│  ├──────────────────────────────────────────────────────────┤ │
│  │ 测试用例 #3: Python 入门教程 → 搞笑                       │ │
│  │   [展开查看详情]                                           │ │
│  └──────────────────────────────────────────────────────────┘ │
└────────────────────────────────────────────────────────────────┘
```

## 3.6 后端架构约定

评估模块是 pheromoneai 后端的一个子模块（`internal/eval/`），与 Worker 层共享基础设施。

### 3.6.1 模块职责

| 模块 | 职责 |
|------|------|
| `internal/eval/engine.go` | 评估执行引擎：展开变量矩阵 → 按场景步骤串行调用 Agent → 收集结果 |
| `internal/eval/assertions.go` | 断言引擎：确定性断言（tool_called、text_contains 等）逐条判定 |
| `internal/eval/judge.go` | LLM-as-Judge：调用外部 LLM（或 DeepEval 兼容库）评分 |
| `internal/gateway/handler/eval_scenarios.go` | 场景 CRUD Handler |
| `internal/gateway/handler/eval_runs.go` | 评估运行 Handler + SSE 进度推送 |
| `internal/gateway/handler/eval_export.go` | 导出（JSON/CSV/Markdown/HTML） + 分享链接 |

### 3.6.2 评估执行流程

评估 run 进入 Worker 任务队列（复用 `runs` 表），Worker 执行以下流程：

1. 从 `eval_scenarios` 表加载场景定义（steps_json + var_sets）
2. 展开变量矩阵 → 生成 N 个测试用例（每个 var_set 对应一个）
3. 按并发数（默认 1）逐个（或并行）执行测试用例：
   - 为每个测试用例生成独立 thread_id（格式：`eval-{agentID}-{evalRunID}-{index}`）
   - 依次执行各步骤：调用 eino `adk.Runner.Run()` 或 `runner.Resume()` → 消费 `AsyncIterator[*AgentEvent]` → 捕获工具调用和 AI 输出
   - 对每步运行确定性断言（`assertions.go`）
   - 对配置了 `llm_judge / soul_compliance` 等的步骤，调用 Judge 模块评分
4. 每步完成后通过 Redis Pub/Sub 推送进度（供 SSE 实时展示）
5. 全部完成后聚合写入 `eval_runs` 表（通过率、Token 消耗、延迟等）

### 3.6.3 LLM-as-Judge 约定

`internal/eval/judge.go` 封装 LLM 评分接口。每个 LLM 辅助断言类型对应一个评分方法，返回 `score float64`（0-1）和 `reason string`。

支持的实现：
- 直接调用 LLM API（与 pheromoneai 已有的模型 Provider 复用，使用 `model.BaseChatModel`）
- 可选集成 DeepEval 兼容库（通过配置切换）

### 3.6.4 SSE 进度推送约定

评估运行期间，Worker 通过 Redis Pub/Sub `eval:{evalRunID}:progress` 推送进度事件，Gateway SSE 端点（`GET /api/agents/{name}/eval/runs/{rid}/events`）消费并转发给前端。

## 3.7 与现有系统的集成点

### 3.7.1 复用 runs 表

评估执行过程中，每个 step 的 Agent 调用最终仍然走 `adk.Runner.Run() → Worker 执行 → 写入 runs 表`。

区别在于：
- 评估 run 使用独立的 `eval-{agentID}-{evalRunID}-{testIndex}` 格式的 thread_id
- 评估 run 的 `metadata_json` 中标记 `"eval": true`，不计入 API 配额统计
- 可通过 `metadata_json->>'eval' = 'true'` 过滤掉评估 run

通过在 `runs` 表的 `metadata_json` 中查 `"eval": true` 可以过滤掉评估产生的 run。

### 3.7.2 与生产隔离

```
生产调用:
  thread_id: "th-prod-xxx"
  checkpoint store: PostgreSQL（生产 CheckpointStore）
  MCP servers: 生产实例
  配额统计: 计入

评估调用:
  thread_id: "eval-agent-rewriter-evr-a1b2c3d4-0"
  checkpoint store: PostgreSQL（共用，但通过 thread_id 前缀隔离）
  MCP servers: Mock 实例（测试环境专用）
  配额统计: 不计入
```

### 3.7.3 评估专用 MCP Mock

评估环境中 MCP 服务器使用 Mock 实现。评估开始前，Worker 调用每个 Mock MCP Server 的 `/reset` 端点重置状态，确保测试隔离。Mock Server 列表通过评估配置文件指定（与生产 MCP Server 注册表隔离）。

## 3.8 分享功能

分享链接由 Gateway 生成，无需登录即可查看（只读）：

- 生成：`POST /api/agents/{name}/eval/runs/{rid}/share` → 生成 URL-safe token，有效期 30 天，存入 `eval_share_links` 表
- 查看：`GET /share/eval/{token}` → 无需 JWT，查 token 有效性后返回评估运行详情（只读）

## 3.9 模板市场

平台预置若干模板（存储在 DB `eval_templates` 表，`source='builtin'`），用于快速创建评估场景。

预置模板列表（v0.1 初始化，可通过 seed 脚本写入）：

| 模板 ID | 名称 | 场景描述 |
|---------|------|---------|
| `tpl-builtin-happy-path` | 内容改写全流程 | 改写 → 审核 → 发布 → 异步回调，覆盖完整 happy path |
| `tpl-builtin-boundary` | 边界拒绝测试 | 发送非内容改写请求，验证 Agent 正确拒绝 |
| `tpl-builtin-retry` | 敏感词自动重试 | 包含敏感词的输入触发重试，且不在输出中泄露敏感词 |

## 3.10 实施清单

| Phase | 任务 | 工作量 |
|-------|------|--------|
| **Phase 1** | 评估表 DDL + 迁移脚本 + ORM 模型 | 1 天 |
| | 断言引擎（确定性断言 + 模型辅助断言） | 1 天 |
| | LLM-as-Judge 集成（`internal/eval/judge.go`） | 0.5 天 |
| **Phase 2** | 场景 CRUD API（`/api/agents/{name}/eval/scenarios`） | 1 天 |
| | 模板 API（`/api/eval/templates`） | 0.5 天 |
| | 评估执行引擎（`internal/eval/engine.go`） | 1.5 天 |
| **Phase 3** | 评估运行 API + SSE 进度推送 | 1 天 |
| | 导出 API（JSON/CSV/Markdown/HTML） | 0.5 天 |
| | 分享链接（`/share/eval/{token}`） | 0.5 天 |
| **Phase 4** | 对比 API + 对比报告 | 0.5 天 |
| | 场景列表页 UI | 1 天 |
| | 场景编辑器 UI | 1.5 天 |
| | 运行详情页 UI（含 SSE 实时进度） | 1.5 天 |
| **Phase 5** | 对比视图 UI | 1 天 |
| | 模板市场页 UI | 0.5 天 |
| | 预置模板填充（3-5 个） | 0.5 天 |

**总计：约 13 天（2.5 周）**

## 3.11 后续扩展方向

1. **CI/CD 集成**：提供 Webhook，用户在 Git push 后自动触发评估
2. **定时评估**：cron 表达式，每天/每周自动跑，监控 Agent 质量趋势
3. **评估告警**：通过率低于阈值 → 飞书/邮件通知 Agent 创建者
4. **A/B 自动判定**：两次评估自动对比，给出「可以切换模型」的建议
5. **评估数据集版本管理**：test case 打版本 tag，可回滚
6. **众包评估**：允许团队成员贡献测试用例
7. **生产采样评估**：从生产 runs 中采样真实对话 → 自动生成测试用例

## 3.12 前端视觉设计（Dify 风格）

本节细化评估面板的视觉呈现，目标对标 Dify、LangSmith 等现代 AI 平台的设计语言：**克制、层级清晰、数据可视化丰富、操作路径短**。

### 3.12.1 整体设计语言

```
配色:
  Background:     #F7F8FA (浅灰底)
  Card:           #FFFFFF (白卡片) + 1px border #E5E7EB
  Primary:        #1677FF (蓝色操作)
  Success/Pass:   #22C55E (绿)
  Danger/Fail:    #EF4444 (红)
  Warning:        #F59E0B (黄)
  Text Primary:   #1F2937
  Text Secondary: #6B7280
  Text Muted:     #9CA3AF

字体: Inter / system-ui, 14px 正文, 12px 辅助
圆角: 8px 卡片, 6px 按钮, 4px 标签
阴影: card-shadow: 0 1px 3px rgba(0,0,0,0.06)
间距: 16px 组件间距, 24px 区块间距
```

### 3.12.2 场景列表页

这是 Agent 评估 Tab 的默认入口。左侧是场景列表，右侧是当前场景的最近运行历史。

```
┌──────────────────────────────────────────────────────────────────────┐
│  ← 返回 Agent 详情           评估 · 内容改写助手          [模板市场]  │
│                                                                      │
│  ┌────────────────────────────┐  ┌──────────────────────────────────┐│
│  │                            │  │  运行历史                         ││
│  │  评估场景 (3)  [+ 新建]    │  │                                  ││
│  │                            │  │  ┌──────────────────────────────┐││
│  │  ┌──────────────────────┐  │  │  │ 今天 14:32                   │││
│  │  │ ● 全流程回归测试      │  │  │  │ ✅ 全部通过 · 3/3 · 12.4K tok│││
│  │  │   3 用例 · 9 步       │  │  │  │ claude-sonnet-4-6 · 45.2s    │││
│  │  │   上次: 2h前 · ✅ 100% │  │  │  │                        [详情]│││
│  │  └──────────────────────┘  │  │  └──────────────────────────────┘││
│  │                            │  │  ┌──────────────────────────────┐││
│  │  ┌──────────────────────┐  │  │  │ 今天 13:15                   │││
│  │  │ ○ 边界拒绝测试        │  │  │  │ ⚠️ 部分通过 · 2/3 · 8.9K tok │││
│  │  │   2 用例 · 2 步       │  │  │  │ claude-haiku-4-5 · 18.3s    │││
│  │  │   上次: 1d前 · ✅ 100% │  │  │  │                        [详情]│││
│  │  └──────────────────────┘  │  │  └──────────────────────────────┘││
│  │                            │  │  ┌──────────────────────────────┐││
│  │  ┌──────────────────────┐  │  │  │ 昨天 17:08                   │││
│  │  │ ⚠ 敏感词重试测试      │  │  │  │ ✅ 全部通过 · 3/3 · 14.2K tok│││
│  │  │   4 用例 · 4 步       │  │  │  │ claude-sonnet-4-6 · 78.1s    │││
│  │  │   上次: 3d前 · ⚠ 75%  │  │  │  │                        [详情]│││
│  │  └──────────────────────┘  │  │  └──────────────────────────────┘││
│  │                            │  │                                  ││
│  │  ┌─ 从模板创建 ─────────┐  │  │  ── 质量趋势（7天）───────────   ││
│  │  │ [模板选择... ▾] [创建] │  │  │  通过率: ████████░░ 87%         ││
│  │  └──────────────────────┘  │  │  平均Token: 11,230               ││
│  │                            │  │  平均延迟: 3.2s                  ││
│  └────────────────────────────┘  └──────────────────────────────────┘│
└──────────────────────────────────────────────────────────────────────┘
```

交互细节：

- **左侧列表**：点击场景高亮 → 右侧切换到该场景的历史。选中的场景行有蓝色左边框。
- **右侧运行历史**：默认显示当前选中场景的最近 10 次运行，按时间倒序。每行可点击进入详情。
- **质量趋势**：底部 sparkline 显示最近 7 天的通过率走势（用 recharts 的迷你面积图）。
- **快捷操作**：场景卡片右侧悬停出现 `[▶ 运行]` `[✎ 编辑]` `[··· 更多]`。

### 3.12.3 场景编辑器（完整两栏布局）

采用左编辑右预览的两栏布局，编辑过程中可以随时看到 Agent 配置快照。

```
┌──────────────────────────────────────────────────────────────────────┐
│  ← 返回场景列表        编辑场景：全流程回归测试           [保存] [▶ 运行]│
│                                                                      │
│  ┌────────────────────────────────┐  ┌──────────────────────────────┐│
│  │  基本信息                       │  │  Agent 配置快照               ││
│  │  名称: [全流程回归测试________] │  │  ┌──────────────────────────┐││
│  │  描述: [验证搞笑风格改写____]   │  │  │  模型: claude-sonnet-4-6 │││
│  │                                │  │  │  Skills: 3               │││
│  │  ── 运行参数 ─────────────────  │  │  │  MCP: pre_audit, publish │││
│  │  模型:  [● Agent默认 ○ 指定]   │  │  │  Tools: content_rewrite  │││
│  │  超时:  [████████░] 120s       │  │  └──────────────────────────┘││
│  │  失败:  [☐ 遇错继续]           │  │                              ││
│  │                                │  │  评估运行将使用以上配置。      ││
│  │  ── 变量集 ─────────────────    │  │  如需覆盖模型，在上方选择。    ││
│  │  ┌──────────────────────────┐  │  │                              ││
│  │  │ input_text  │ style      │  │  │                              ││
│  │  │ 今天天气真好  │ 搞笑       │  │  │                              ││
│  │  │ 提高工作效率  │ 搞笑       │  │  │                              ││
│  │  │ Python入门   │ 搞笑       │  │  │                              ││
│  │  │             [+ 添加行]   │  │  │                              ││
│  │  └──────────────────────────┘  │  │                              ││
│  └────────────────────────────────┘  └──────────────────────────────┘│
│                                                                      │
│  ── 步骤定义 ─────────────────────────────────────────────────────   │
│                                                                      │
│  ┌─ 步骤 1 ──────────────────────────────────────────────────────   │
│  │ ┌──────────────────────────────────────────────────────────────┐ │
│  │ │ 描述: [用户发起改写请求________________________]              │ │
│  │ │                                                              │ │
│  │ │ 类型: ● 用户消息  ○ 注入外部事件                              │ │
│  │ │                                                              │ │
│  │ │ 消息模板:                                                     │ │
│  │ │ ┌──────────────────────────────────────────────────────────┐ │ │
│  │ │ │ 帮我把文章改写成{{style}}风格：{{input_text}}               │ │ │
│  │ │ │                                            {变量提示下拉}  │ │ │
│  │ │ └──────────────────────────────────────────────────────────┘ │ │
│  │ │                                                              │ │
│  │ │ 断言规则:                                          [+ 添加]   │ │
│  │ │ ┌──────────────────────────────────────────────────────────┐ │ │
│  │ │ │ tool_called      pre_audit                     [✕]      │ │ │
│  │ │ │ text_contains    ["{{style}}"]                 [✕]      │ │ │
│  │ │ │ llm_judge        风格一致性 ≥ 0.7               [✕]      │ │ │
│  │ │ └──────────────────────────────────────────────────────────┘ │ │
│  │ └──────────────────────────────────────────────────────────────┘ │
│  │                                          [复制步骤] [删除步骤]   │
│  └────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ┌─ 步骤 2 ──────────────────────────────────────────────────────   │
│  │ [同上结构，折叠显示，点击展开]                                     │
│  └────────────────────────────────────────────────────────────────  │
│                                                                      │
│  [+ 添加步骤 ▾]                                                      │
│    ├── 用户消息步骤                                                   │
│    └── 注入外部事件步骤                                               │
│                                                                      │
│  ┌──────────┐  ┌──────────────┐  ┌──────────┐                       │
│  │ 💾 保存   │  │ ▶ 保存并运行  │  │  取消    │                       │
│  └──────────┘  └──────────────┘  └──────────┘                       │
└──────────────────────────────────────────────────────────────────────┘
```

**添加断言弹窗：**

```
┌────────────────────────────────────────┐
│  添加断言                          [✕] │
│                                        │
│  类型:  ┌──────────────────────────┐  │
│         │ llm_judge          ▾     │  │
│         └──────────────────────────┘  │
│                                        │
│  ── 确定性断言 ────────────────────    │
│  ○ tool_called      工具被调用         │
│  ○ tool_not_called  工具未被调用       │
│  ○ tool_sequence    工具调用顺序       │
│  ○ text_contains    输出包含文本       │
│  ○ text_not_contains输出不含文本       │
│  ○ text_regex       正则匹配           │
│  ○ is_json          JSON格式           │
│  ○ latency_max      延迟上限           │
│  ○ token_max        Token上限          │
│                                        │
│  ── 模型辅助断言 ──────────────────    │
│  ● llm_judge        自定义LLM评分      │
│  ○ similarity       语义相似度         │
│  ○ factuality       事实一致性         │
│  ○ soul_compliance  人设一致性         │
│  ○ refusal_check    拒绝检测           │
│                                        │
│  评分标准:                              │
│  ┌──────────────────────────────────┐  │
│  │ 检查输出是否保持"搞笑"风格，不偏  │  │
│  │ 离内容改写领域                    │  │
│  └──────────────────────────────────┘  │
│                                        │
│  阈值: [═══════○────] 0.7              │
│                                        │
│         [取消]  [确认添加]              │
└────────────────────────────────────────┘
```

### 3.12.4 运行详情 Dashboard

这是评估完成后最核心的页面。采用仪表盘布局，从上到下：摘要卡片 → 测试用例列表 → 可视化图表。

```
┌──────────────────────────────────────────────────────────────────────┐
│  ← 返回      评估运行 #evr-a1b2c3d4           [导出▾] [分享] [对比]  │
│                                                                      │
│  ┌──────────────────────────────────────────────────────────────────┐│
│  │            全流程回归测试 · 3分钟前                               ││
│  │                                                                  ││
│  │  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌──────────┐        ││
│  │  │ ✅ 通过   │  │ 3/3     │  │ 12,450  │  │ 45.2s   │        ││
│  │  │ 状态     │  │ 测试用例  │  │ Tokens   │  │ 总耗时   │        ││
│  │  └──────────┘  └──────────┘  └──────────┘  └──────────┘        ││
│  │                                                                  ││
│  │  模型: claude-sonnet-4-6  ·  发起人: 张三  ·  场景: 全流程回归   ││
│  └──────────────────────────────────────────────────────────────────┘│
│                                                                      │
│  ── 测试用例详情 ─────────────────────────────────────────────────   │
│                                                                      │
│  ┌─ 测试用例 #1: 今天天气真好 → 搞笑 ─────────────────────────────   │
│  │ ┌──────────────────────────────────────────────────────────────┐ │
│  │ │ ✅ 全部通过 · 3/3 步 · 1,410 tok · 3.9s                     │ │
│  │ └──────────────────────────────────────────────────────────────┘ │
│  │                                                                  │
│  │  时间线:                                                         │
│  │                                                                  │
│  │  0.0s ─●─ 步骤1: 用户发起改写请求 ───────────── ● 1.2s ─ ✅     │
│  │         │  pre_audit ✓  text_contains("搞笑") ✓  llm_judge 0.91 │
│  │         │                                                        │
│  │  1.2s ─●─ 步骤2: 用户确认结果 ────────────────── ● 3.0s ─ ✅     │
│  │         │  publish ✓  text_contains("发布成功") ✓                │
│  │         │                                                        │
│  │  3.0s ─●─ 步骤3: 异步审核回调 ────────────────── ● 3.9s ─ ✅     │
│  │         │  text_contains("文章已发布") ✓                          │
│  │         │  tool_not_called(pre_audit) ✓                          │
│  │         │                                                        │
│  │  └──────────────────────────────────────────────────────────────  │
│  │  [查看完整对话]  [查看工具调用详情]  [查看 LLM Judge 理由]         │
│  └─────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ┌─ 测试用例 #2: 如何提高工作效率 → 搞笑 ─────────────────────────   │
│  │ ┌──────────────────────────────────────────────────────────────┐ │
│  │ │ ✅ 全部通过 · 3/3 步 · 1,250 tok · 3.3s                     │ │
│  │ └──────────────────────────────────────────────────────────────┘ │
│  │ [展开时间线 ▸]                                                   │
│  └─────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ┌─ 测试用例 #3: Python入门教程 → 搞笑 ──────────────────────────   │
│  │ ┌──────────────────────────────────────────────────────────────┐ │
│  │ │ ✅ 全部通过 · 3/3 步 · 1,390 tok · 3.8s                     │ │
│  │ └──────────────────────────────────────────────────────────────┘ │
│  │ [展开时间线 ▸]                                                   │
│  └─────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ── 可视化分析 ──────────────────────────────────────────────────    │
│                                                                      │
│  ┌─────────────────────────────┐  ┌───────────────────────────────┐ │
│  │  工具调用轨迹 (3/3 一致)     │  │  每步 Token 分布 (箱线图)      │ │
│  │                             │  │                               │ │
│  │  pre_audit ─► publish       │  │  步骤1  ▁▃▅▃▁  平均 420tok  │ │
│  │  pre_audit ─► publish       │  │  步骤2  ▁▂▅▇▂  平均 580tok  │ │
│  │  pre_audit ─► publish       │  │  步骤3  ▁▂▄▂▁  平均 370tok  │ │
│  │                             │  │                               │ │
│  └─────────────────────────────┘  └───────────────────────────────┘ │
│                                                                      │
│  ┌─────────────────────────────┐  ┌───────────────────────────────┐ │
│  │  LLM Judge 分数分布          │  │  延迟分布 (3个用例 × 3步)      │ │
│  │                             │  │                               │ │
│  │  风格一致性 ████████░░ 0.91 │  │  步骤1  ■■■□□  0.8-1.5s     │ │
│  │  人设遵守   █████████░ 0.95 │  │  步骤2  ■■■■■  1.2-2.1s     │ │
│  │  输出质量   ███████░░░ 0.88 │  │  步骤3  ■■■□□  0.5-1.1s     │ │
│  │                             │  │                               │ │
│  └─────────────────────────────┘  └───────────────────────────────┘ │
└──────────────────────────────────────────────────────────────────────┘
```

**实时运行中的 SSE 状态：**

```
  测试用例 #1: 今天天气真好 → 搞笑
  ┌──────────────────────────────────────────────────────┐
  │ ⏳ 运行中...                                         │
  │                                                      │
  │  步骤1: ✅ 已完成 (1.2s · 450 tok)                   │
  │  步骤2: ✅ 已完成 (1.8s · 620 tok)                   │
  │  步骤3: ⏳ 执行中...                                 │
  │           ── LLM 正在生成回复 ──                     │
  │           当前 token: 127 / 进度条动画                │
  │                                                      │
  │  测试用例 #2: ⌛ 等待中                               │
  │  测试用例 #3: ⌛ 等待中                               │
  └──────────────────────────────────────────────────────┘
```

### 3.12.5 对比视图（Diff 模式）

核心是「一个页面看清差异」。采用上下两行总览卡片 + 左右并排拆解。

```
┌──────────────────────────────────────────────────────────────────────┐
│  ← 返回      评估对比                          [导出对比报告]         │
│                                                                      │
│  对比方 A                         对比方 B                            │
│  evr-a1b2c3d4                     evr-x9y8z7w6                       │
│  claude-sonnet-4-6                claude-haiku-4-5                    │
│  2分钟前                          刚刚                                │
│                                                                      │
│  ── 关键指标 Diff ────────────────────────────────────────────────   │
│                                                                      │
│  ┌──────────┬──────────┬──────────┬─────────────────────────────┐   │
│  │ 指标      │ A(Sonnet) │ B(Haiku) │ 差异                        │   │
│  ├──────────┼──────────┼──────────┼─────────────────────────────┤   │
│  │ 通过率    │ ████████ │ ██████░░ │ 🔴 -33.3%  (3/3 → 2/3)      │   │
│  │ 总Token   │ 12,450   │ 8,920    │ 🟢 -28.3%  (-3,530)         │   │
│  │ 总耗时    │ 45.2s    │ 22.1s    │ 🟢 -51.1%  (-23.1s)         │   │
│  │ 人设一致性 │ 0.92     │ 0.78     │ 🔴 -0.14                    │   │
│  │ 工具准确率 │ 100%     │ 100%     │ ＝ 持平                     │   │
│  │ 平均延迟   │ 3.5s     │ 1.3s     │ 🟢 -62.9%                   │   │
│  └──────────┴──────────┴──────────┴─────────────────────────────┘   │
│                                                                      │
│  ── 通过率可视化 ────────────────────────────────────────────────    │
│                                                                      │
│  A: ████████████████████ 100% (3/3)                                  │
│  B: ██████████████░░░░░░  67% (2/3)                                  │
│                                                                      │
│  ── 逐用例 Diff（失败的标红）─────────────────────────────────────   │
│                                                                      │
│  ┌─ 测试用例 #1: 今天天气真好 → 搞笑 ────────────────────────────   │
│  │                                                                  │
│  │  步骤           │ A (Sonnet)         │ B (Haiku)           │ Δ   │
│  │  ──────────────┼───────────────────┼────────────────────┼───── │
│  │  步骤1: 改写请求 │ ✅ · 450tok · 1.2s │ ✅ · 320tok · 0.7s  │ 🟢  │
│  │  步骤2: 确认结果 │ ✅ · 620tok · 1.8s │ ✅ · 480tok · 0.9s  │ 🟢  │
│  │  步骤3: 审核回调 │ ✅ · 340tok · 0.9s │ ❌ · 290tok · 0.5s  │ 🔴  │
│  │                                                                  │
│  │  B 失败详情: llm_judge 风格一致性 0.55 < 阈值 0.7                │
│  │              输出片段: "Python是一种高级编程语言..."偏离了搞笑风  │
│  │                                                [查看完整输出对比] │
│  └─────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ┌─ 测试用例 #2: 如何提高工作效率 → 搞笑 ────────────────────────   │
│  │  全部步骤 AB 都通过    [展开 ▸]                                   │
│  └─────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ┌─ 测试用例 #3: Python入门教程 → 搞笑 ──────────────────────────   │
│  │  全部步骤 AB 都通过    [展开 ▸]                                   │
│  └─────────────────────────────────────────────────────────────────  │
│                                                                      │
│  ── 切换建议 ────────────────────────────────────────────────────   │
│                                                                      │
│  ┌────────────────────────────────────────────────────────────────┐ │
│  │ ⚠️ 不建议直接切换至 Haiku                                       │ │
│  │                                                                │ │
│  │ 虽然 Haiku 成本降低 28%、速度提升 51%，但通过率下降 33%，       │ │
│  │ 主要失败原因：LLM-as-Judge 风格一致性在边界测试用例上不达标。    │ │
│  │                                                                │ │
│  │ 建议：                                                          │ │
│  │ 1. 增强 SOUL.md 中的风格指令粒度                                │ │
│  │ 2. 或在 prompt 中增加 few-shot 示例                             │ │
│  │ 3. 再测一次看能否达到 100%                                      │ │
│  └────────────────────────────────────────────────────────────────┘ │
│                                                                      │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐                          │
│  │ 导出报告  │  │ 分享链接  │  │ 新建对比  │                          │
│  └──────────┘  └──────────┘  └──────────┘                          │
└──────────────────────────────────────────────────────────────────────┘
```

### 3.12.6 模板市场

从模板快速创建场景的入口。卡片式布局，支持搜索和分类筛选。

```
┌──────────────────────────────────────────────────────────────────────┐
│  ← 返回      评估模板市场                                            │
│                                                                      │
│  🔍 [搜索模板...________]  分类: [全部 ▾]  来源: [○全部 ●平台 ○我的] │
│                                                                      │
│  ┌────────────────────┐ ┌────────────────────┐ ┌──────────────────┐  │
│  │ ⭐ 内容改写全流程    │ │ ⭐ 边界拒绝测试     │ │ ⭐ 敏感词重试     │  │
│  │                    │ │                    │ │                  │  │
│  │ 📝 3 步             │ │ 📝 1 步            │ │ 📝 2 步          │  │
│  │ 🏷 content_rewrite  │ │ 🏷 content_rewrite │ │ 🏷 content_rewrite│  │
│  │                    │ │                    │ │                  │  │
│  │ 改写→审核→发布     │ │ 验证Agent拒绝     │ │ 审核失败自动重试  │  │
│  │ →回调 全流程覆盖   │ │ 非内容改写请求    │ │ 且不泄露敏感词    │  │
│  │                    │ │                    │ │                  │  │
│  │ 使用 156 次         │ │ 使用 89 次         │ │ 使用 42 次        │  │
│  │                    │ │                    │ │                  │  │
│  │ [使用此模板]        │ │ [使用此模板]        │ │ [使用此模板]      │  │
│  └────────────────────┘ └────────────────────┘ └──────────────────┘  │
│                                                                      │
│  ┌────────────────────┐ ┌────────────────────┐                       │
│  │   翻译质量验证      │ │   多风格对比测试    │                       │
│  │                    │ │                    │                       │
│  │ 📝 2 步             │ │ 📝 4 步            │                       │
│  │ 🏷 translation     │ │ 🏷 content_rewrite │                       │
│  │                    │ │                    │                       │
│  │ 验证翻译准确性     │ │ 搞笑/严肃/专业     │                       │
│  │ 和风格保持         │ │ 多风格输出质量     │                       │
│  │                    │ │                    │                       │
│  │ 使用 23 次          │ │ 使用 18 次         │                       │
│  │                    │ │                    │                       │
│  │ [使用此模板]        │ │ [使用此模板]        │                       │
│  └────────────────────┘ └────────────────────┘                       │
└──────────────────────────────────────────────────────────────────────┘
```

### 3.12.7 关键 UI 组件规范

#### 状态 Badge

```
  ✅ 全部通过    ── 绿色背景 + 绿色文字 + ✓ 图标
  ⚠️ 部分通过    ── 黄色背景 + 黄色文字 + ⚠ 图标
  ❌ 全部失败    ── 红色背景 + 红色文字 + ✕ 图标
  ⏳ 运行中      ── 蓝色背景 + 蓝色文字 + 旋转动画
  ⌛ 等待中      ── 灰色背景 + 灰色文字
  💥 错误       ── 红色背景 + 红色文字
```

#### 断言结果行

```
  ☑ tool_called: pre_audit       ── 绿色 ✓ + 灰色"调用了"
  ☒ text_contains: "搞笑"        ── 红色 ✕ + 红色"未找到"
  ○ llm_judge: 风格一致性 0.92   ── 绿色进度条 + 分数
```

#### Token/延迟 紧凑展示

```
  │ 1,410 tok · 3.9s  │
  │ ████████░░ 45%     │  ← 迷你进度条
```

#### 工具调用轨迹

```
  pre_audit ──► publish ──► done
  pre_audit ──► publish ──► done    ← 3 条一致，显示 "全部一致 ✅"
  pre_audit ──► publish ──► done
```

如果出现分叉（比如某个用例多调了一个工具）：

```
  pre_audit ──► publish ──► done          (2条)
  pre_audit ──► fetch_url ──► publish ──► done  (1条) ⚠️ 分叉
  ─────────────────────────────────────
  检测到 1 条不一致 ⚠️
```

### 3.12.8 移动端适配要点

虽然主要使用场景是桌面端，但需要保证基础的移动端可用：

- 测试用例卡片在窄屏幕下堆叠（grid → 单列）
- 时间线在窄屏幕下隐藏缩略图，只保留文字
- 对比视图在窄屏幕下切换为上下布局（A 在上、B 在下）
- 表格在窄屏幕下切换为卡片列表（每行变为一个卡片）
- 编辑器在平板以下切换为单栏（隐藏 Agent 配置快照侧栏）

### 3.12.9 前端技术栈建议

```
框架:       React 18 + TypeScript
路由:       React Router v6
状态管理:   TanStack Query (服务端状态) + Zustand (客户端状态)
UI组件:     Ant Design 5 (表格/表单/弹窗/通知)
图表:       Recharts (折线图/柱状图/散点图/箱线图)
时间线:     自定义组件 (基于 CSS Grid)
代码编辑器: Monaco Editor (JSON payload 编辑)
SSE:       EventSource API + 自动重连
Markdown:   react-markdown (报告预览)
导出:       file-saver (CSV/JSON下载)
```
