# Spec Delta: eval-panel

## ADDED Requirements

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
