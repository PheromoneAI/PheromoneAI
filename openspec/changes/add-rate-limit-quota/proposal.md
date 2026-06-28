# Change: Rate Limit & Quota 中间件

## Why

`rate-limit-quota` spec 定义了 4 维度配额（Token 总量 / 每用户每日 / 每用户每小时 / RPM），Redis 计数 + Gateway 中间件 + Worker 核账机制。

本 proposal 实现：

1. `agent_quotas` 表 CRUD（已在 schema 中定义，本 proposal 加 handler）
2. Gateway QuotaMiddleware：按 RPM → 每用户 → Token 预占 顺序检查
3. Token 预占 + Worker 核账
4. caller 解析：Bearer/HMAC → API Token；JWT → user_id；A2A → caller_agent_id
5. 软限模式 + Redis 降级失败-放行
6. 5 个 Prometheus 指标 + 限流响应头

完成本 proposal 后，外部 API 的滥用风险得到控制，可作为 v0.1 上线的最后一道防线。

## What Changes

- 新增 `internal/ratelimit` 包：
  - `middleware.go`：QuotaMiddleware
  - `redis_counter.go`：4 个维度的计数器封装
  - `caller_resolver.go`：解析 caller 字符串
  - `token_reconciler.go`：Worker 核账
  - `quota_store.go`：agent_quotas CRUD
- 替换 `add-agent-external-api` 的限流占位中间件
- 替换 `add-async-mcp-callback` 的 callback 限流占位
- 新增管理 API：GET / PUT / DELETE quota, GET usage, GET history
- 新增 Worker 端 reconciler 调用（在 Runner.Execute 终态后）
- 写入 `runs.metadata_json.token_preallocated` 字段（Gateway 写）
- 写入 `runs.metadata_json.caller_id` 字段（便于 history 查询）
- 5 个 Prometheus 指标
- 软限模式：触发 `quota_warn` 写入 `run_events` 表

## Impact

- 影响 spec：`rate-limit-quota` ADDED Requirements（中间件实现顺序、caller 解析优先级、Token 预占算法、核账事务边界、降级策略、UI 集成约定）
- 影响代码：
  - 新建 `internal/ratelimit/{middleware,redis_counter,caller_resolver,token_reconciler,quota_store}.go`
  - 新建 `internal/gateway/handler/quota_handler.go`
  - 新建 `internal/store/pg/queries/agent_quotas.sql`
  - 修改 `internal/gateway/server.go`：装配中间件 + 路由
  - 修改 `internal/worker/runner.go`：完成 run 后调 reconciler

## Dependencies

- `add-schema-agents`（agent_quotas 表，已存在）
- `add-rbac-middleware`（RequireAgentRole）
- `add-agent-credentials`（Authenticator + token id）
- `add-agent-external-api`（路由组占位已存在）
- `add-worker-with-eino`（Runner 完成 hook）
- `add-streambridge-redis`（Redis 连接池）
- `bootstrap-postgres-and-redis`

## Non-goals

- 不实现"全平台总配额"（公司级，v0.2）
- 不实现"动态配额自动调整"（机器学习驱动，v0.2+）
- 不实现"用户主动 buy more quota"（商业化场景，无）
- 不实现"配额账单导出"（对内系统，无）
- 不实现"按日/周/月柔性窗口"（仅日历自然周期）
- 不实现 IP 维度限流（Gateway 前置 K8s ingress / nginx 已能做）
- 不实现"按 caller 类型分桶限流"（如 IM 渠道单独限额，v0.2）
