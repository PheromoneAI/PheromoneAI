# Change: 评估面板（场景 / 断言 / Judge / 模板 / 分享）

## Why

`eval-panel` spec 定义了完整评估面板，是 v0.1 区别于"调试型 Agent 框架"的核心质量保障能力：

- 6 张表（4 张已在 `add-schema-eval-and-config` 中创建）
- 断言引擎（确定性 + LLM-as-Judge）
- 评估执行引擎（复用 Worker + eino runner）
- 与生产隔离（thread 前缀 + metadata + 跳过配额/记忆）
- SSE 进度推送
- 3 个预置 builtin 模板
- 分享链接（30 天 URL-safe token）
- 对比聚合

本 proposal 一次性实现完整评估面板，作为 v0.1 上线的关键差异化能力。

## What Changes

- 新增 `internal/eval` 包：
  - `engine.go`：评估执行主循环
  - `assertions.go`：12 种确定性断言
  - `judge.go`：5 种 LLM-as-Judge
  - `var_expander.go`：变量替换 + var_sets 展开
  - `share.go`：分享链接生成与校验
  - `comparator.go`：评估对比
- 新增评估 handler（场景 / 模板 / 运行 / 导出 / 分享 / 对比）：12 个端点
- 新增 SSE 进度端点：`GET /api/agents/{name}/eval/runs/{rid}/events`
- 新增 SSE 转发：Worker 推 Redis Pub/Sub `eval:{rid}:progress`，Gateway 转发
- 新增分享端点：`GET /share/eval/{token}` 无需 JWT
- 新增 mock MCP `/reset` 调用入口
- 修改 Worker：识别 `assistant_id='eval_engine'` 类型 run → 调 eval.Engine 而非普通 runner
- 修改 MemoryMiddleware：检测 metadata.eval=true 跳过
- 修改 QuotaMiddleware：评估专用路由不经过；评估子 run 的 metadata.eval=true 跳过
- 5 个 Prometheus 指标

## Impact

- 影响 spec：`eval-panel` ADDED Requirements（引擎实现细节、断言执行顺序、SSE 事件类型、分享链接安全、对比聚合算法、Worker eval_engine 类型识别）
- 影响代码：
  - 新建 `internal/eval/{engine,assertions,judge,var_expander,share,comparator}.go`
  - 新建 `internal/gateway/handler/eval_{scenario,run,template,share,compare}_handler.go`
  - 新建 `internal/store/pg/queries/eval_*.sql`
  - 修改 `internal/worker/runner.go`：分发 assistant_id='eval_engine'
  - 修改 `internal/memory/middleware.go`：eval 跳过（已含在 add-memory-system）
  - 修改 `internal/gateway/server.go` 注册 12 个端点
  - 新建 seed 脚本：3 个预置模板

## Dependencies

- `add-schema-eval-and-config`（6 张表 + 3 个 seed 模板已建）
- `add-rbac-middleware`（RequireAgentRole）
- `add-worker-with-eino`（eino runner 复用）
- `add-model-management`（LLM Judge 调用 Provider）
- `add-streambridge-redis`（SSE 转发基础）
- `add-async-mcp-callback`（external_event 注入复用）
- `add-memory-system`（MemoryMiddleware 已识别 eval 标记）
- `add-rate-limit-quota`（已识别 eval 标记跳过）

## Non-goals

- 不实现"评估自动调度"（定时跑回归，v0.2）
- 不实现"评估指标基线告警"（如新版本通过率比基线低 → 告警，v0.2）
- 不实现"评估数据集导入"（CSV 批量 var_sets，v0.2，仅支持 Web 表单录入）
- 不实现 prompt fuzz testing（如自动生成对抗样本，v0.2+）
- 不实现"评估调度配额"（评估并发数限制，v0.2 视压力）
- 不实现"Judge 自训练"（用历史人工标注微调 Judge，v0.2+）
- 不实现"评估 A/B test"（多版本对比已通过 compare 端点支持，无须 A/B 框架）
