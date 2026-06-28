# Tasks

## 1. 评估引擎入口

- [ ] 1.1 `internal/eval/engine.go`：
```go
type Engine struct {
    store EvalStore
    pub   streambridge.Publisher
    runner *worker.Runner
    judge  Judge
    mcpResetURLs []string  // 配置中的 mock MCP /reset URL 列表
}

func (e *Engine) Run(ctx context.Context, evalRunID string) error
```
- [ ] 1.2 Run 流程：
  1. SELECT eval_runs + JOIN eval_scenarios 拿配置
  2. 展开 var_sets 矩阵生成 test_cases
  3. 调 mock MCP /reset (并发)
  4. 按 parallel_test_cases 并行 / 串行执行 test_case
  5. 每个 test_case：跑 steps_json 顺序步骤
  6. 步骤执行：构造消息 → 调 adk.Runner.Run/Resume → 收集 tool_calls + ai_output → 跑断言
  7. 写 eval_step_results / eval_run_results / eval_runs
  8. PUBLISH `eval:{rid}:progress` 进度事件
- [ ] 1.3 错误：写 eval_runs.error_message + status=failed

## 2. var_expander

- [ ] 2.1 `internal/eval/var_expander.go`：
- [ ] 2.2 `ExpandVarSets(varSets []map[string]any) [][]map[string]any`：
  - 笛卡尔积展开 var_sets（多组变量交叉组合）
  - 或简单按 index 一一对应（spec scenario 未定义，默认 index 对应）
  - v0.1 简化：一组 var_set = 一个 test_case（不交叉），var_sets 数组长度 = test_case 数
- [ ] 2.3 `Substitute(template string, vars map[string]any) string`：
  - 替换 `{{var_name}}` 为对应值
  - 同样应用于 assertion config 中的值

## 3. 断言引擎

- [ ] 3.1 `internal/eval/assertions.go`：
```go
type AssertionEngine struct{}

func (a *AssertionEngine) Check(ctx, assertion Assertion, stepCtx StepContext) AssertionResult
```
- [ ] 3.2 12 种确定性断言：
  - Tool 类：`tool_called`、`tool_not_called`、`tool_sequence`、`tool_call_count`、`tool_arg_match`
  - 文本类：`text_contains`、`text_not_contains`、`text_regex`
  - 结构类：`is_json`
  - 资源类：`latency_max`、`token_max`、`cost_max`
- [ ] 3.3 StepContext 含：
  - tool_calls：[]ToolCallEvent
  - ai_output：string
  - latency_ms：int
  - tokens_used：int
  - cost_usd：float64

## 4. LLM Judge

- [ ] 4.1 `internal/eval/judge.go`：
- [ ] 4.2 5 种 LLM 断言：
  - `llm_judge`：自定义 criteria
  - `similarity`：与 expected 语义相似度
  - `factuality`：事实一致性
  - `soul_compliance`：从 Agent.soul 提取规则评分
  - `refusal_check`：应拒绝
- [ ] 4.3 调用 LLMProvider：
  - 优先 Agent 自带 model
  - 配置 `eval.judge_model_id` 指定平台默认 judge 模型
- [ ] 4.4 Prompt 模板（每种 5 个，集中在 `judge_prompts.go`）
- [ ] 4.5 解析 LLM 返回 JSON `{score: float, reason: string}`，失败 → result.Status=error

## 5. 评估专用 Worker 入口

- [ ] 5.1 `internal/worker/runner.go` 修改：检测 `agent_id == 'eval_engine'`（v0.1 用特殊值标识）→ 调 eval.Engine.Run 而非 Agent runner
- [ ] 5.2 改进：用 metadata_json.eval_run_id 字段区分（更稳健）：
  - run.metadata_json 含 eval_run_id → Engine.Run(ctx, eval_run_id)
  - 不含 → 普通 Agent runner
- [ ] 5.3 Engine 完成后正常更新 runs.status

## 6. 与生产隔离

- [ ] 6.1 thread_id 强制 `eval-{agent_id}-{eval_run_id}-{index}` 前缀
- [ ] 6.2 metadata_json `{eval: true, eval_run_id, eval_test_index}`
- [ ] 6.3 MemoryMiddleware 已识别（在 add-memory-system 中处理）
- [ ] 6.4 QuotaMiddleware 已识别（在 add-rate-limit-quota 中处理）
- [ ] 6.5 评估专用路由不经过 QuotaMiddleware

## 7. Mock MCP /reset

- [ ] 7.1 `internal/eval/mock_mcp.go`：
- [ ] 7.2 配置 `eval.mock_mcp_servers: [{url, headers?}]`
- [ ] 7.3 评估开始前并发 POST {url}/reset
- [ ] 7.4 reset 失败 → WARN 日志，继续执行（不强制 fail）

## 8. SSE 进度

- [ ] 8.1 Worker 用 `streambridge.Publisher.Publish` 或独立 Pub/Sub？
- [ ] 8.2 选 Pub/Sub `eval:{rid}:progress`（轻量，无需 Stream 持久化）
- [ ] 8.3 7 种事件类型（spec 已定义）：started, test_case_started, step_started, step_completed, test_case_completed, completed, error
- [ ] 8.4 `GET /api/agents/{name}/eval/runs/{rid}/events`：
  - JWT + `RequireAgentRole("admin","write","read")`
  - SUBSCRIBE Redis Pub/Sub
  - 转 SSE 帧
  - 收到 completed → 关闭

## 9. 场景 CRUD

- [ ] 9.1 `eval_scenarios` CRUD handler：6 个端点（list/post/get/put/delete/duplicate）
- [ ] 9.2 中间件：write 以上写、read 以上读
- [ ] 9.3 校验：
  - steps_json 至少 1 步
  - var_sets 与 user_message 中 `{{var}}` 一致
  - assertion type 在合法集合内

## 10. 模板管理

- [ ] 10.1 `GET /api/eval/templates?category=...`：任意已登录
- [ ] 10.2 `POST /api/eval/templates`：用户创建（system 字段=false）
- [ ] 10.3 `POST /api/eval/templates/{tid}/use`：复制到目标 agent 的 eval_scenarios
- [ ] 10.4 seed 脚本：3 个 builtin 模板（add-schema-eval-and-config 已含）

## 11. 评估运行 API

- [ ] 11.1 `POST /api/agents/{name}/eval/scenarios/{sid}/runs`：启动
  - 中间件：write 以上
  - INSERT eval_runs + eval_run_results + eval_step_results 占位
  - INSERT 特殊 runs 行（agent_id='eval_engine' 或者带 metadata.eval_run_id 标记）
  - 返回 `{eval_run_id}`
- [ ] 11.2 `GET /api/agents/{name}/eval/runs[?status=...]`：列表
- [ ] 11.3 `GET /api/agents/{name}/eval/runs/{rid}`：详情含所有 step result
- [ ] 11.4 `POST /api/agents/{name}/eval/runs/{rid}/cancel`：复用 add-run-cancel-mechanism

## 12. 导出 / 报告

- [ ] 12.1 `GET /api/agents/{name}/eval/runs/{rid}/export?format=json|csv`
- [ ] 12.2 `GET /api/agents/{name}/eval/runs/{rid}/report?format=markdown|html`
- [ ] 12.3 markdown 报告模板（Go text/template）

## 13. 分享链接

- [ ] 13.1 `internal/eval/share.go`：
- [ ] 13.2 `POST /api/agents/{name}/eval/runs/{rid}/share`：
  - 中间件：admin
  - body 可选 `{require_password?: bool, password?: string}`
  - 生成 32 字节 URL-safe token (base64url)
  - 若 require_password=true → 存 bcrypt(password)
  - INSERT eval_share_links, expires_at=NOW()+30 days
  - 返回 `{share_url, expires_at}`
- [ ] 13.3 `GET /share/eval/{token}`：
  - 不经过 JWT 中间件（独立路由组）
  - 校验 token 存在 + 未过期
  - require_password=true 时校验 X-Share-Password header
  - 返回评估报告 JSON 或 HTML
  - UPDATE access_count + last_accessed_at（异步）

## 14. 对比

- [ ] 14.1 `POST /api/agents/{name}/eval/compare`：
  - body `{run_id_a, run_id_b}`
  - 聚合 diff：通过率 / Token / 时长 / 工具准确率 / Judge 分数
  - 按 test_case 对齐两次步骤结果
  - 规则：通过率下降 >10% → suggestion="not_recommended"
  - 否则 "recommended_to_switch"
  - 返回 `{comparison_id (in-memory cache), summary, test_cases_diff: [...]}`
- [ ] 14.2 `GET /api/agents/{name}/eval/compare/{cid}`：从内存缓存读取（TTL 10 分钟）

## 15. 错误码

- [ ] 15.1 错误码：
  - `scenario_not_found` (404)
  - `eval_run_not_found` (404)
  - `invalid_var_sets` (400)
  - `invalid_assertion_type` (400)
  - `share_token_invalid` (401)
  - `share_token_expired` (410)
  - `share_password_required` (401)

## 16. 指标

- [ ] 16.1 `eval_runs_total{agent_id, status}` (Counter)
- [ ] 16.2 `eval_test_cases_total{agent_id, status}` (Counter)
- [ ] 16.3 `eval_assertions_total{type, status}` (Counter)
- [ ] 16.4 `eval_judge_latency_seconds{type}` (Histogram)
- [ ] 16.5 `eval_run_duration_seconds{agent_id}` (Histogram)

## 17. 配置

- [ ] 17.1 `eval:`
```yaml
eval:
  judge_model_id: ""   # 留空用 Agent 自带，指定 team_models.id 用平台 Judge
  mock_mcp_servers: []
  share_default_ttl_days: 30
  parallel_test_cases_default: 1
  comparison_cache_ttl_minutes: 10
```

## 18. 测试

- [ ] 18.1 `assertions_test.go`：12 种确定性断言
- [ ] 18.2 `judge_test.go`：5 种 LLM Judge（mock LLM）
- [ ] 18.3 `var_expander_test.go`：变量替换
- [ ] 18.4 `engine_test.go`：完整 1 scenario × 2 test_case × 2 step 流程（mock runner）
- [ ] 18.5 `share_test.go`：token 生成 / 校验 / 密码

## 19. 集成测试

- [ ] 19.1 testcontainers PG + Redis + 启动 Worker：
  - 创建 scenario → 启动 eval_run → 等 completed → 验证 step_results 完整

## 20. 文档

- [ ] 20.1 docs/eval-design.md：评估流程 + 断言类型 + Judge 实现
- [ ] 20.2 docs/api/eval.md：完整 API + 分享流程示例
- [ ] 20.3 docs/eval-scenarios.md：内置 3 模板说明
