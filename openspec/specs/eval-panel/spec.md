# eval-panel Specification

## Purpose

Agent 质量保障模块。Team 用户在 Agent 详情页"评估" Tab 中：
- 创建多轮场景（含变量集 + 步骤 + 断言）
- 运行评估，复用 Worker 执行 Agent
- 查看通过率、Token、延迟、工具调用轨迹
- 对比不同评估（不同模型 / 不同 prompt）
- 分享只读报告

与生产隔离：评估 run 通过 `thread_id` 前缀 `eval-` 和 `metadata_json.eval=true` 标记，不计入配额、不污染生产记忆。

详细背景见 `docs/requirements/03-evaluation.md`。
## Requirements
### Requirement: 评估数据模型

系统 SHALL 使用 6 张评估表：`eval_templates`、`eval_scenarios`、`eval_runs`、`eval_run_results`、`eval_step_results`、`eval_share_links`。详细 DDL 见 `docs/requirements/03-evaluation.md § 3.2.3`。

测试用例（test_case）和步骤（step）的**定义**以 JSONB 形式内嵌在 `eval_scenarios.steps_json` / `var_sets` 中，**不**拆为独立表。

#### Scenario: eval_scenarios 表结构

- **WHEN** 系统初始化
- **THEN** `eval_scenarios` 表包含：
  - `scenario_id`（PK）
  - `agent_id`（FK to agents, ON DELETE CASCADE）
  - `name`、`description`、`template_id?`、`eval_config`（JSONB）
  - `var_sets`（JSONB 数组，每项是一组变量值，展开为一个 test_case）
  - `steps_json`（JSONB 数组，每步含 `description`、`user_message`、`assertions`、`inject_external_event?`）
  - 时间戳、`created_by`

#### Scenario: eval_runs 表

- **WHEN** 启动评估
- **THEN** INSERT 一行 `eval_runs`，`status='pending'`、`snapshot_config` 快照当前 Agent 配置（model/skills/soul_md_version）
- **AND** 创建对应数量的 `eval_run_results`（每个变量组合一行）和 `eval_step_results`（每步一行）

#### Scenario: 分享链接表

- **WHEN** 用户创建分享链接
- **THEN** INSERT `eval_share_links` 行，`share_token` 是 URL-safe 随机串，`expires_at = NOW() + 30 days`

---

### Requirement: 断言类型

系统 SHALL 支持两大类断言：确定性断言（无 LLM）和模型辅助断言（LLM-as-Judge）。

#### Scenario: 确定性断言

- **WHEN** step.assertions 包含确定性类型
- **THEN** 支持以下类型：
  - `tool_called` / `tool_not_called` / `tool_sequence` / `tool_call_count` / `tool_arg_match`
  - `text_contains` / `text_not_contains` / `text_regex`
  - `is_json`
  - `latency_max` / `token_max` / `cost_max`
- **AND** 由 `internal/eval/assertions.go` 引擎逐条判定

#### Scenario: 模型辅助断言

- **WHEN** step.assertions 包含 LLM-as-Judge 类型
- **THEN** 支持：
  - `llm_judge`：自定义评分标准
  - `similarity`：语义相似度
  - `factuality`：事实一致性
  - `soul_compliance`：人设一致性
  - `refusal_check`：应拒绝回答
- **AND** 由 `internal/eval/judge.go` 调用 LLM 评分，返回 `score (0-1)` 和 `reason`

#### Scenario: 断言结果结构

- **WHEN** 任一断言执行完毕
- **THEN** 结果结构形如：
```go
type AssertionResult struct {
    Type     string  // 类型
    Status   string  // "pass" / "fail" / "error"
    Expected string  // 人类可读期望值
    Actual   string  // 人类可读实际值
    Score    float64 // LLM 0-1 分数（仅 LLM 断言）
    Reason   string  // LLM 判断理由
    Message  string  // 错误信息
}
```
- **AND** 序列化为 JSON 存入 `eval_step_results.assertion_results` 字段

---

### Requirement: 评估执行引擎

系统 SHALL 在 Worker 进程中通过 `internal/eval/engine.go` 执行评估，与普通 run 共享 worker pool 和 eino runner。

#### Scenario: 执行入口

- **WHEN** 用户启动评估 `POST /api/agents/{name}/eval/scenarios/{sid}/runs`
- **THEN** Gateway：
  1. SELECT `eval_scenarios` 拿到配置
  2. 展开 `var_sets` 矩阵生成 N 个 test_case
  3. INSERT `eval_runs`（status=pending）、N 个 `eval_run_results`、M 个 `eval_step_results`
  4. 同时 INSERT 一行特殊 `runs` 入队让 Worker 抢（`metadata_json.eval_run_id`、`assistant_id='eval_engine'`）
  5. 返回 `{eval_run_id}` 让前端订阅 SSE

#### Scenario: Worker 执行评估

- **WHEN** Worker 抢到 `assistant_id='eval_engine'` 类型的 run
- **THEN** 调 `eval.Engine.Run(ctx, eval_run_id)`：
  1. 加载 `eval_scenarios.steps_json` + `var_sets`
  2. 按 `parallel_test_cases`（默认 1）并行 / 串行执行测试用例
  3. 每个 test_case 用独立 thread_id（`eval-{agent_id}-{eval_run_id}-{index}`）
  4. 调用评估专用 MCP `/reset` 端点重置 mock 状态
  5. 依步骤执行：构造消息 → 调 `adk.Runner.Run/Resume` → 消费事件 → 捕获 tool_calls 和 ai_output
  6. 跑确定性断言 + LLM Judge
  7. 写入 `eval_step_results` / `eval_run_results`
  8. PUBLISH Redis `eval:{eval_run_id}:progress` 推进度事件
  9. 全部完成 → 聚合写 `eval_runs`（通过率 / Token / 延迟）

#### Scenario: 变量替换

- **WHEN** 步骤的 `user_message` 含 `{{var_name}}` 占位符
- **THEN** 引擎从对应 `var_set` 中取值替换
- **AND** 同样对断言 `value` 中的占位符做替换（如 `text_contains: ["{{expected_style}}"]`）

#### Scenario: 外部事件注入

- **WHEN** 步骤的 `inject_external_event` 非空
- **THEN** 引擎构造 `<external_event>` SystemMessage
- **AND** 调用 `runner.Resume` 时注入此消息（不是普通 user_message）

---

### Requirement: 与生产隔离

系统 SHALL 通过 thread_id 前缀 + metadata 标记隔离评估 run，不影响生产记忆和配额。

#### Scenario: thread_id 前缀

- **WHEN** 执行评估 test_case
- **THEN** thread_id = `eval-{agent_id}-{eval_run_id}-{index}`
- **AND** 不与生产 thread_id 冲突

#### Scenario: 评估 run 不计入配额

- **WHEN** Worker 处理评估子 run（assistant_id=真实 agent_id 但通过 eval engine 触发）
- **THEN** `runs.metadata_json` 含 `"eval": true`
- **AND** rate-limit-quota 中间件遇到此标记直接跳过配额扣减

#### Scenario: 评估专用 MCP Mock

- **WHEN** 评估开始
- **THEN** 引擎依配置文件 `eval.mock_mcp_servers` 调用每个 Mock MCP 的 `POST /reset`
- **AND** Mock MCP 列表与生产 MCP 注册表隔离

#### Scenario: 评估不污染生产记忆

- **WHEN** 评估 run 完成
- **THEN** memory-system 的 MemoryMiddleware 检测 `metadata_json.eval=true` → 跳过记忆提取
- **AND** 不向 `agent_memories` 写入任何数据

---

### Requirement: 评估 API 端点

系统 SHALL 提供以下 API（JWT 鉴权 + Agent Read/Write/Admin 按操作区分）。

#### Scenario: 场景管理

- **GIVEN** Agent Write 以上权限
- **THEN** 系统提供：
  - `GET /api/agents/{name}/eval/scenarios`
  - `POST /api/agents/{name}/eval/scenarios`
  - `GET /api/agents/{name}/eval/scenarios/{sid}`
  - `PUT /api/agents/{name}/eval/scenarios/{sid}`
  - `DELETE /api/agents/{name}/eval/scenarios/{sid}`
  - `POST /api/agents/{name}/eval/scenarios/{sid}/duplicate`

#### Scenario: 模板管理

- **GIVEN** 任意已登录用户
- **THEN** 系统提供：
  - `GET /api/eval/templates[?category=...]`
  - `POST /api/eval/templates`（用户创建）
  - `POST /api/eval/templates/{tid}/use` → 从模板创建场景

#### Scenario: 评估运行

- **GIVEN** Agent Write 以上权限
- **THEN** 系统提供：
  - `POST /api/agents/{name}/eval/scenarios/{sid}/runs` → 启动评估
  - `GET /api/agents/{name}/eval/runs` → 列表
  - `GET /api/agents/{name}/eval/runs/{rid}` → 详情（含每个用例 + 步骤结果）
  - `POST /api/agents/{name}/eval/runs/{rid}/cancel` → 取消
  - `GET /api/agents/{name}/eval/runs/{rid}/events` → SSE 实时进度

#### Scenario: 结果导出

- **GIVEN** Agent Read 以上权限
- **THEN** 系统提供：
  - `GET /api/agents/{name}/eval/runs/{rid}/export?format=json|csv`
  - `GET /api/agents/{name}/eval/runs/{rid}/report?format=markdown|html`
  - `POST /api/agents/{name}/eval/runs/{rid}/share` → 生成分享链接

#### Scenario: 对比

- **GIVEN** Agent Read 以上权限
- **THEN** 系统提供：
  - `POST /api/agents/{name}/eval/compare`，body `{run_id_a, run_id_b}`
  - `GET /api/agents/{name}/eval/compare/{cid}`

---

### Requirement: SSE 进度推送

系统 SHALL 在评估运行期间通过 Redis Pub/Sub `eval:{eval_run_id}:progress` 推送进度事件，Gateway SSE 端点转发给前端。

#### Scenario: 事件类型

- **WHEN** Worker 执行评估
- **THEN** 按以下事件类型推送（数据 JSON 格式）：
  - `started`: `{total_test_cases, estimated_duration}`
  - `test_case_started`: `{test_index, input_vars}`
  - `step_started`: `{test_index, step_order, description}`
  - `step_completed`: `{test_index, step_order, status, tokens, latency_ms}`
  - `test_case_completed`: `{test_index, status, passed_steps, failed_steps, tokens}`
  - `completed`: `{pass_rate, total_tokens, total_duration_ms}`
  - `error`: `{test_index?, step_order?, message}`

#### Scenario: SSE 端点

- **WHEN** 前端 GET `/api/agents/{name}/eval/runs/{rid}/events`
- **THEN** Gateway SUBSCRIBE Redis `eval:{rid}:progress`
- **AND** 每条消息转 SSE frame：`event: {event_type}\ndata: {json}\n\n`
- **AND** 收到 `completed` 后关闭 SSE 连接

---

### Requirement: LLM-as-Judge 集成

系统 SHALL 在 `internal/eval/judge.go` 提供 LLM 评分接口，复用 pheromoneai 已有 Provider（`model.BaseChatModel`）。

#### Scenario: Judge 接口

- **GIVEN** judge.go 包
- **THEN** 暴露：
```go
type Judge interface {
    Evaluate(ctx context.Context, assertionType string, config map[string]any, output string, context string) (*JudgeResult, error)
}

type JudgeResult struct {
    Score   float64
    Reason  string
    Success bool
}
```

#### Scenario: 评分 Prompt

- **WHEN** 调用 `Evaluate(type='llm_judge', config={criteria: "搞笑风格", threshold: 0.7}, output="...")`
- **THEN** 构造 Prompt：`请对以下输出按"{{criteria}}"评分，给出 0-1 分数和理由。输出: {{output}}`
- **AND** 解析 LLM 响应得到 score 和 reason
- **AND** `success = score >= threshold`

#### Scenario: SOUL 合规

- **WHEN** `assertionType=soul_compliance`，config 含 `check_types=["domain","style","boundary"]`
- **THEN** 从 `agents.soul` 提取领域/风格/边界规则
- **AND** 构造检查标准并评分

---

### Requirement: 评估模板

系统 SHALL 预置至少 3 个 builtin 模板，平台启动时通过 seed 脚本写入 `eval_templates` 表。

#### Scenario: 预置模板列表

- **WHEN** 平台首次部署
- **THEN** seed 脚本写入：
  - `tpl-builtin-happy-path`：内容改写全流程
  - `tpl-builtin-boundary`：边界拒绝测试
  - `tpl-builtin-retry`：敏感词自动重试

#### Scenario: 模板使用

- **WHEN** 用户 POST `/api/eval/templates/{tid}/use`，body `{agent_id, name?}`
- **THEN** 复制模板 `scenario_json` 到新 `eval_scenarios` 行
- **AND** `template_id` 记为来源模板 ID

---

### Requirement: 分享链接

系统 SHALL 支持生成短时效（默认 30 天）URL-safe token，凭 token 无需登录查看只读评估报告。

#### Scenario: 创建分享链接

- **WHEN** Agent Admin POST `/api/agents/{name}/eval/runs/{rid}/share`，body 可选 `{require_password?: true, password?: "..."}`
- **THEN** INSERT `eval_share_links` 行
- **AND** 返回 `{share_url: "https://pheromoneai.example.com/share/eval/{token}", expires_at}`

#### Scenario: 访问分享链接

- **WHEN** 任意人 GET `/share/eval/{token}`
- **THEN** 不需要 JWT
- **AND** 查 `eval_share_links` 表，token 有效且未过期则返回评估报告 JSON 或 HTML
- **AND** UPDATE `access_count++`、`last_accessed_at=NOW()`

#### Scenario: 密码保护

- **WHEN** `eval_share_links.require_password=true`
- **THEN** GET 必须带 `?password=` 或 `X-Share-Password` 头
- **AND** 校验 `password_hash`，错误返回 401

#### Scenario: 过期清理

- **WHEN** CronJob 每日运行
- **THEN** `DELETE FROM eval_share_links WHERE expires_at < NOW() - INTERVAL '7 days'`（过期后保留 7 天再删，便于审计）

---

### Requirement: 评估对比

系统 SHALL 支持两次评估运行的并排对比，输出关键指标 diff 和按 test_case 的步骤对比。

#### Scenario: 对比聚合

- **WHEN** POST `/api/agents/{name}/eval/compare`，body `{run_id_a, run_id_b}`
- **THEN** 服务端聚合：
  - 通过率 diff
  - Total tokens diff
  - 总耗时 diff
  - 工具调用准确率 diff
  - LLM judge 分数 diff
- **AND** 按 test_case 维度对齐两次 run 的步骤结果
- **AND** 给出"建议是否切换"文字结论（基于规则：通过率下降 >10% 不建议切换）

---

### Requirement: 监控指标

系统 SHALL 暴露以下 Prometheus 指标：

| 指标 | 类型 | 标签 | 说明 |
|------|------|------|------|
| `eval_runs_total` | Counter | agent_id, status | 评估运行计数 |
| `eval_test_cases_total` | Counter | agent_id, status | test_case 计数 |
| `eval_assertions_total` | Counter | type, status | 断言执行计数 |
| `eval_judge_latency_seconds` | Histogram | type | LLM Judge 调用延迟 |
| `eval_run_duration_seconds` | Histogram | agent_id | 评估总耗时 |

#### Scenario: 指标采集

- **WHEN** 评估各阶段触发
- **THEN** 对应指标 SHALL 自增或观测

### Requirement: Engine 触发与生命周期

系统 SHALL 通过 `runs.metadata_json.eval_run_id` 字段触发评估引擎，Worker 识别后调 `eval.Engine.Run` 而非默认 Agent runner，主流程复用 Worker pool + 心跳 + cancel。

#### Scenario: Worker 分发

- **WHEN** Worker FetchAndLock 拿到 run
- **AND** runs.metadata_json 含 `eval_run_id`
- **THEN** 调 `eval.Engine.Run(ctx, eval_run_id)`
- **AND** SHALL NOT 走默认 Agent runner.Execute

#### Scenario: Engine 完成后更新 runs

- **WHEN** Engine.Run 返回
- **THEN** Worker UPDATE runs SET status='success'/'failed' + completed_at
- **AND** 不调 PublishEnd（评估事件走专门 Pub/Sub 频道）

#### Scenario: Engine 内部 ctx cancel

- **WHEN** Worker CancelRegistry 触发 ctx 取消
- **THEN** Engine 在当前 test_case 完成后退出循环
- **AND** eval_runs.status='cancelled'

### Requirement: var_sets 展开规则

系统 SHALL 在 v0.1 用 zip（一一对应）模式展开 var_sets：一组 var_set 对应一个 test_case。

#### Scenario: zip 展开

- **WHEN** eval_scenarios.var_sets = `[{a:1, b:2}, {a:3, b:4}]`
- **THEN** 生成 2 个 test_case：
  - test_case 0：vars={a:1, b:2}
  - test_case 1：vars={a:3, b:4}
- **AND** SHALL NOT 笛卡尔积

#### Scenario: var_sets 为空

- **WHEN** var_sets = `[]`
- **THEN** 视为 1 个 test_case，vars={}

#### Scenario: 变量替换

- **WHEN** step.user_message = `"翻译: {{text}}"`，vars={text: "Hello"}
- **THEN** 实际发送消息 `"翻译: Hello"`
- **AND** 同样替换 assertion.config 中的 `{{var}}` 占位

### Requirement: 确定性断言实现

系统 SHALL 在 `internal/eval/assertions.go` 实现 12 种确定性断言，每种返回结构化 `AssertionResult`。

#### Scenario: 断言类型集

- **GIVEN** AssertionEngine.Check
- **THEN** SHALL 支持以下 12 种：
  - Tool 类：tool_called, tool_not_called, tool_sequence, tool_call_count, tool_arg_match
  - 文本类：text_contains, text_not_contains, text_regex
  - 结构类：is_json
  - 资源类：latency_max, token_max, cost_max

#### Scenario: 结果结构

- **WHEN** 任一确定性断言执行完毕
- **THEN** 返回 `AssertionResult{Type, Status:"pass"|"fail"|"error", Expected, Actual, Message}`
- **AND** Score 字段 = 0（仅 LLM 断言才有）

#### Scenario: 所有断言都跑（不短路）

- **WHEN** step 含多个断言且第一个 fail
- **THEN** 仍跑剩余断言
- **AND** 用户能看到所有维度的 pass/fail

### Requirement: LLM-as-Judge 实现

系统 SHALL 在 `internal/eval/judge.go` 实现 5 种 LLM 断言，每种构造对应 Prompt 调 LLMProvider，解析 JSON `{score, reason}`。

#### Scenario: 断言类型集

- **GIVEN** Judge.Evaluate
- **THEN** SHALL 支持：
  - `llm_judge`（自定义 criteria）
  - `similarity`（与 expected 语义相似度）
  - `factuality`（事实一致性）
  - `soul_compliance`（从 Agent.soul 提取规则评分）
  - `refusal_check`（应拒绝）

#### Scenario: 模型选择

- **WHEN** 启动 Judge
- **THEN** 优先用 `config.eval.judge_model_id` 指定的 team_models 行
- **AND** 留空时用 Agent 自带 model

#### Scenario: 解析失败处理

- **WHEN** LLM 返回非 JSON 或缺 score 字段
- **THEN** AssertionResult.Status = "error"
- **AND** Message = "judge_response_invalid"
- **AND** 不影响其他断言

#### Scenario: success 阈值

- **WHEN** Judge.Evaluate 返回 score=0.8 且 config.threshold=0.7
- **THEN** AssertionResult.Status = "pass"

### Requirement: SSE 进度推送频道

系统 SHALL 使用独立 Redis Pub/Sub 频道 `eval:{eval_run_id}:progress` 推送评估进度，前端 SSE 端点订阅后转发。

#### Scenario: 事件类型集

- **WHEN** Engine 各阶段触发
- **THEN** Publish 以下事件之一：
  - `started`: `{total_test_cases, estimated_duration}`
  - `test_case_started`: `{test_index, input_vars}`
  - `step_started`: `{test_index, step_order, description}`
  - `step_completed`: `{test_index, step_order, status, tokens, latency_ms}`
  - `test_case_completed`: `{test_index, status, passed_steps, failed_steps, tokens}`
  - `completed`: `{pass_rate, total_tokens, total_duration_ms}`
  - `error`: `{test_index?, step_order?, message}`

#### Scenario: SSE 端点订阅

- **WHEN** 前端 GET `/api/agents/{name}/eval/runs/{rid}/events`
- **AND** JWT + RBAC 通过
- **THEN** Gateway SUBSCRIBE Redis `eval:{rid}:progress`
- **AND** 转 SSE 帧 `event: {type}\ndata: {json}\n\n`
- **AND** 收到 completed 事件后关闭连接

#### Scenario: 已结束的 eval run

- **WHEN** SSE 连接发起时 eval_runs.status 已是终态
- **THEN** Gateway 立即从 DB 读取结果构造 completed 事件 + 关闭
- **AND** 不订阅 Pub/Sub（避免无限等待）

### Requirement: 评估运行隔离实现

系统 SHALL 通过 thread_id 前缀 + metadata 标记隔离评估 run，不污染生产记忆与配额。

#### Scenario: thread_id 前缀

- **WHEN** Engine 执行某 test_case
- **THEN** thread_id = `"eval-" + agent_id + "-" + eval_run_id + "-" + index`

#### Scenario: metadata 标记

- **WHEN** Engine 构造子 run（如调 eino Runner）
- **THEN** runs.metadata_json 含 `{eval: true, eval_run_id, eval_test_index}`

#### Scenario: 记忆系统跳过

- **GIVEN** add-memory-system 的 MemoryMiddleware 已识别 metadata.eval=true 跳过
- **WHEN** 评估子 run 完成
- **THEN** 不写 agent_memories

#### Scenario: 配额跳过

- **GIVEN** add-rate-limit-quota 的 QuotaMiddleware 已识别 metadata.eval=true
- **WHEN** 评估子 run 进入 Quota 检查
- **THEN** 跳过所有维度
- **AND** Reconciler 也跳过 Token 核账

### Requirement: Mock MCP /reset

系统 SHALL 在评估开始前并发 POST 所有配置的 mock MCP `/reset` 端点重置假数据状态，失败仅 WARN 不阻塞。

#### Scenario: 配置加载

- **WHEN** 启动 Engine
- **THEN** 从 `config.eval.mock_mcp_servers` 读 URL 列表
- **AND** 列表为空时跳过

#### Scenario: 并发 reset

- **WHEN** 列表非空
- **THEN** 并发 POST `{url}/reset`
- **AND** 任一失败 → WARN 日志，继续
- **AND** 全部成功 → 进入下一步

### Requirement: 评估场景 CRUD

系统 SHALL 提供 6 个场景管理端点，权限按 RBAC 矩阵区分。

#### Scenario: 端点清单

- **GIVEN** Agent Write 以上权限
- **THEN** 提供：
  - `GET /api/agents/{name}/eval/scenarios`（列表）
  - `POST /api/agents/{name}/eval/scenarios`（创建）
  - `GET /api/agents/{name}/eval/scenarios/{sid}`（详情）
  - `PUT /api/agents/{name}/eval/scenarios/{sid}`（更新）
  - `DELETE /api/agents/{name}/eval/scenarios/{sid}`（删除）
  - `POST /api/agents/{name}/eval/scenarios/{sid}/duplicate`（复制）

#### Scenario: 场景校验

- **WHEN** POST / PUT 提交 body
- **THEN** 校验：
  - steps_json 至少 1 步
  - var_sets 中变量名与 user_message 占位符一致（非严格，仅警告）
  - 每个 assertion.type 在 17 种合法集合内（12 确定性 + 5 LLM）
- **AND** 失败 400 `invalid_var_sets` 或 `invalid_assertion_type`

### Requirement: 评估运行 API

系统 SHALL 提供评估启动 / 列表 / 详情 / 取消 / SSE 5 个端点。

#### Scenario: 启动评估

- **WHEN** Agent Write+ POST `/api/agents/{name}/eval/scenarios/{sid}/runs`
- **THEN** Gateway 在事务内：
  1. INSERT eval_runs（status=pending, snapshot_config 含当前 Agent 配置）
  2. INSERT N 行 eval_run_results（按 var_sets 展开数量）
  3. INSERT M 行 eval_step_results 占位
  4. INSERT 一行 runs（agent_id = 真实 agent_id, metadata_json.eval_run_id = eval_run_id）
- **AND** 返回 201 `{eval_run_id}`

#### Scenario: 列表

- **WHEN** Agent Read+ GET `/api/agents/{name}/eval/runs?status=...&page=...`
- **THEN** 返回分页结构

#### Scenario: 详情

- **WHEN** GET `/api/agents/{name}/eval/runs/{rid}`
- **THEN** 返回 eval_runs + 关联 eval_run_results + eval_step_results
- **AND** 含每步断言结果数组

#### Scenario: 取消

- **WHEN** Agent Write+ POST `/api/agents/{name}/eval/runs/{rid}/cancel`
- **THEN** 复用 add-run-cancel-mechanism 的 cancelRun helper
- **AND** Engine 在下个 test_case 退出
- **AND** eval_runs.status='cancelled'

### Requirement: 模板管理

系统 SHALL 提供 3 个模板端点，任意已登录可读，用户可创建自家模板，平台预置 3 个 builtin 模板。

#### Scenario: 列表

- **WHEN** 已登录用户 GET `/api/eval/templates?category=...`
- **THEN** 返回所有 system + 自家创建的 organization 模板
- **AND** 不展示其他用户的私有模板

#### Scenario: 使用模板

- **WHEN** Agent Write+ POST `/api/eval/templates/{tid}/use` body `{agent_id, name?}`
- **THEN** 复制 templates.scenario_json → 新 eval_scenarios 行
- **AND** template_id 记为来源 ID

### Requirement: 分享链接生成与访问

系统 SHALL 提供分享端点生成 30 天 URL-safe token，可选密码保护，独立路由组不经过 JWT 鉴权。

#### Scenario: 创建分享

- **WHEN** Agent Admin POST `/api/agents/{name}/eval/runs/{rid}/share` 提交可选密码
- **THEN** 生成 32 字节 base64url token（43 字符）
- **AND** 密码非空时 bcrypt 加密存储
- **AND** INSERT eval_share_links, expires_at = NOW() + 30 days
- **AND** 返回 `{share_url, expires_at}`

#### Scenario: 访问分享

- **WHEN** 任意人 GET `/share/eval/{token}`
- **THEN** SHALL NOT 经过 JWT 中间件
- **AND** SELECT eval_share_links WHERE token=? AND expires_at > NOW()
- **AND** 未命中 → 401 `share_token_invalid`
- **AND** 已过期 → 410 `share_token_expired`

#### Scenario: 密码保护

- **WHEN** eval_share_links.require_password=true
- **AND** 请求未携带 `X-Share-Password` 或密码错误
- **THEN** 返回 401 `share_password_required`

#### Scenario: 访问统计异步

- **WHEN** 分享成功响应
- **THEN** 异步 UPDATE access_count + 1, last_accessed_at=NOW()
- **AND** 不阻塞响应

### Requirement: 评估对比聚合

系统 SHALL 提供 `POST /api/agents/{name}/eval/compare` 聚合两次评估的差异，返回 suggestion 文字结论。

#### Scenario: 对比聚合

- **WHEN** Agent Read+ POST `/api/agents/{name}/eval/compare` body `{run_id_a, run_id_b}`
- **THEN** 服务端：
  1. SELECT 两个 eval_runs + 所有 eval_run_results + eval_step_results
  2. 计算 diff（pass_rate, total_tokens, duration_ms, tool_accuracy, judge_score_avg）
  3. 按 test_case 索引对齐
  4. 推断 suggestion：
     - 通过率 B - A > -0.10 → "neutral" or "recommended_to_switch"
     - 通过率 B - A < -0.10 → "not_recommended"
- **AND** 返回 `{comparison_id, summary, test_cases_diff}`
- **AND** comparison_id 仅内存缓存（10 分钟），不入库

#### Scenario: 读取对比

- **WHEN** GET `/api/agents/{name}/eval/compare/{cid}`
- **AND** comparison_id 在内存缓存内
- **THEN** 返回完整对比 JSON
- **AND** 超时 (10 分钟) 返回 404，要求重新对比

### Requirement: 评估监控指标

系统 SHALL 暴露 5 个评估专属 Prometheus 指标：

#### Scenario: 指标清单

- **WHEN** Worker / Gateway 启动
- **THEN** 注册：
  - `eval_runs_total{agent_id, status}` (Counter)
  - `eval_test_cases_total{agent_id, status}` (Counter)
  - `eval_assertions_total{type, status}` (Counter)
  - `eval_judge_latency_seconds{type}` (Histogram)
  - `eval_run_duration_seconds{agent_id}` (Histogram)

### Requirement: 错误码

系统 SHALL 在评估子域使用统一错误码：

#### Scenario: 错误码集合

- **WHEN** 评估 API 错误
- **THEN** 错误码 ∈ 下列集合：
  - `scenario_not_found` (404)
  - `eval_run_not_found` (404)
  - `invalid_var_sets` (400)
  - `invalid_assertion_type` (400)
  - `share_token_invalid` (401)
  - `share_token_expired` (410)
  - `share_password_required` (401)
- **AND** 错误响应 body `{error, message, trace_id}`

### Requirement: Eval 分享链接清理 CronJob

系统 SHALL 提供 `eval_share_cleanup` cronjob 每日扫描 expires_at < NOW() - INTERVAL '7 days' 的分享链接物理删除，过期后保留 7 天用于审计。

#### Scenario: 清理 SQL

- **WHEN** cronjob 触发
- **THEN** 执行：
```sql
DELETE FROM eval_share_links
WHERE expires_at < NOW() - INTERVAL '7 days'
RETURNING token;
```
- **AND** 影响行数计入 metric `cronjob_share_links_purged_total`

#### Scenario: 保留期可配

- **WHEN** `config.cronjobs.share_link_purge_after_days` 设为 14
- **THEN** SQL INTERVAL 替换

#### Scenario: 已过期但未到清理期

- **WHEN** expires_at 已过去但不足 7 天
- **THEN** SHALL NOT 删除
- **AND** 分享访问端点仍按 410 expired 返回（不返回报告内容）

#### Scenario: 调度

- **WHEN** K8s CronJob 配置
- **THEN** schedule `"0 2 * * *"`（每日凌晨 2 点）

