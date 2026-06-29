# 评估系统设计 (add-eval-system)

> Phase 8 高级能力之一。评估面板是 v0.1 区别于"调试型 Agent 框架"的核心质量保障能力。

## 概述

评估系统让团队对 Agent 跑结构化的多轮场景，用**确定性断言** + **LLM-as-Judge** 双层校验，产出可对比、可分享的评估报告。评估与生产隔离（独立 thread 前缀 + metadata 标记 + 跳过配额/记忆）。

## 架构

```
admin (JWT)                         worker (eino)
  POST /scenarios/:sid/runs ──┐       │
  ├─ INSERT eval_runs         │       │
  ├─ INSERT eval_run_results  │  runs 表 (metadata.eval_run_id)
  ├─ INSERT eval_step_results │ ──► FetchAndLock ──► Runner.Execute
  └─ INSERT runs (trigger) ───┘                        │
                                                       ▼ metadata.eval_run_id
  GET /runs/:rid/events ◄─── Redis Pub/Sub     eval.Engine.Run
  (SUBSCRIBE eval:{rid}:progress)  ◄────────── PUBLISH 进度事件
                                                       │
                                                       ▼
                                              eval_step_results / eval_run_results
```

- **触发**：admin 写一行 `runs`（`source='eval'`, `metadata.eval_run_id=xxx`, `metadata.eval=true`）。Worker FetchAndLock 抢到 → `Runner.Execute` 检测 `metadata.eval_run_id` → 调 `eval.Engine.Run` 而非默认 eino runner。
- **执行**：Engine 读 eval_runs + scenario，展开 var_sets，对每个 test_case 调 `StepExecutor`（Runner 实现，复用 eino agent 构建）跑每个 step，收集 tool_calls + ai_output + tokens，跑断言，写 step_results。
- **进度**：Engine 通过 `eval:{eval_run_id}:progress` Redis Pub/Sub 频道推 7 种事件。admin 的 SSE 端点订阅转发。**不走 streambridge**（eval 进度是 fire-and-forget，完整结果落 eval 表）。

## var_sets 展开

v0.1 用 **zip（一一对应）**：每个 var_set = 一个 test_case。空 var_sets 视为 1 个空 vars test_case。`{{var}}` 占位符替换应用于 step.user_message + assertion config。

```json
"var_sets": [{"text": "Hello"}, {"text": "World"}]
→ 2 个 test_case，user_message "翻译: {{text}}" 渲染为 "翻译: Hello" / "翻译: World"
```

## 断言

### 12 种确定性断言（`internal/eval/assertions.go`）

| 类别 | 类型 | 说明 |
|------|------|------|
| Tool | `tool_called` / `tool_not_called` | 检查 tool 是否被调用 |
| Tool | `tool_sequence` | tool 调用顺序前缀匹配 |
| Tool | `tool_call_count` | tool 调用次数等于 |
| Tool | `tool_arg_match` | 某 tool 的 args 子集匹配 |
| 文本 | `text_contains` / `text_not_contains` | AI 输出包含/不包含 |
| 文本 | `text_regex` | 正则匹配 |
| 结构 | `is_json` | 输出是合法 JSON |
| 资源 | `latency_max` / `token_max` / `cost_max` | 延迟/Token/成本上限 |

确定性断言先跑（便宜）。**所有断言都跑（不短路）**，让用户看到全部 fail 维度。返回 `AssertionResult{Type, Status, Expected, Actual, Message, Score=0}`。

### 5 种 LLM-as-Judge（`internal/eval/judge.go`）

| 类型 | 说明 |
|------|------|
| `llm_judge` | 自定义 criteria 评分 |
| `similarity` | 与 expected 语义相似度 |
| `factuality` | 与参考事实的一致性 |
| `soul_compliance` | 从 Agent SOUL 提取规则评分 |
| `refusal_check` | 应拒绝（score 1=拒绝） |

Judge 调 LLM，解析 `{score, reason}` JSON，`score >= threshold`（默认 0.7）→ pass。解析失败 → error（不影响其他断言）。LLM Judge 最后跑（慢、贵）。

> **v0.1 Judge 接入**：`JudgeClient` 当前是 noop stub（返回 score=1，judge 断言默认 pass，不阻塞评估）。真实 Judge 接入（eino `BaseChatModel.Generate` + `judge_model_id` 配置）留后续 change——同 Phase 4 provider stub 哲学，确定性 12 断言承载真实质量信号。

## 与生产隔离

- `thread_id = "eval-{agent_id}-{eval_run_id}-{index}"`（每个 test_case 独立 thread）
- `metadata.eval=true` + `eval_run_id` + `eval_test_index`
- `runs.source='eval'`（CHECK 允许）
- `ix_runs_eval` 部分索引（`metadata_json->>'eval'` WHERE `metadata_json?'eval'`）已建（0005）
- MemoryMiddleware / QuotaMiddleware 识别 `metadata.eval=true` 跳过（add-memory-system / add-rate-limit-quota 落地时识别）

## Mock MCP /reset

评估开始前并发 POST 所有配置的 `eval.mock_mcp_servers` 的 `/reset` 端点，重置假数据状态。失败仅 WARN 不阻塞（mock 状态是评估闭环责任）。

## 分享链接

- 32 字节 base64url token（43 字符，2^256 强度）
- 30 天 TTL（`share_default_ttl_days` 可配）
- 可选 bcrypt 密码保护（`X-Share-Password` header）
- 公开端点 `/share/eval/:token` 不经 JWT（独立路由组）
- 访问统计异步累加（不阻塞响应）

## 对比

`POST /api/agents/:name/eval/compare` 聚合两次 eval run 的 diff（pass_rate / total_tokens / duration_ms / tool_accuracy / judge_score_avg），按 test_case 索引对齐，推断 suggestion：

- 通过率 B 比 A 下降 >10% → `not_recommended`
- 通过率 B 比 A 上升 >5% 或 token 省 ≥10% → `recommended_to_switch`
- 否则 → `neutral`

对比结果不入库，内存缓存 10 分钟（`comparison_cache_ttl_minutes` 可配）。

## 指标

| 指标 | 类型 | 标签 |
|------|------|------|
| `eval_runs_total` | Counter | agent_id, status |
| `eval_test_cases_total` | Counter | agent_id, status |
| `eval_assertions_total` | Counter | type, status |
| `eval_judge_latency_seconds` | Histogram | type |
| `eval_run_duration_seconds` | Histogram | agent_id |

无高基数标签（agent_id 受 agent 数量约束）。

## 落点偏差（以现有代码/schema 为准）

1. **eval_runs.status 用 `completed` 非 `success`**（0006 CHECK 约束）。spec/design 写 "status='success'" 是笔误。
2. **eval_runs 缺 `error_message` 列**（0006 漏建），migration 0012 补加（本 change 唯一 schema 变更）。
3. **eval handler 落 `internal/eval/handler`**（非 proposal 的 `internal/gateway/handler`，该目录不存在）。
4. **eval 进度走独立 Pub/Sub `eval:{rid}:progress`**，不复用 streambridge（Publisher 写 run stream，语义不符）。
5. **Engine 直接调 eino runner**（经 `StepExecutor` 接口），不写子 runs 行进队列（避免 pool 槽位死锁）。
6. **Judge 是 noop stub**（LLMProvider.Chat 是 Phase 4 stub 返 ErrNotImplemented）。
7. **eval_runs.production_run_ids 留空数组**（方案 A 不写子 runs）。
