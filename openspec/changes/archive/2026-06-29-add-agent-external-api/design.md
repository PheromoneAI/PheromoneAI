# Design Decisions

## 占位 vs 完整实现

本 proposal 与 Phase 6 高度耦合。两种实现路径：

| 路径 | 取舍 |
|------|------|
| 等 Phase 6 完成后一并实现外部 API | proposal 拆分粒度太粗，相互依赖 |
| 本 proposal 实现"路由 + 中间件 + runs 写入"占位 | URL / 认证已稳定，前端可同步开发；Phase 6 替换内部逻辑 |

**采纳**：占位路径。让前端在 Phase 6 完成前就可以调通"调外部 API 拿到 run_id + 跳转状态轮询页"的最小闭环。

## 占位的可见性

stream 端点行为：

```
HTTP 200
Content-Type: text/event-stream

event: pending
data: {"run_id":"run-xxx"}

[30 秒静默]

event: timeout
data: {"message":"worker_not_implemented"}
```

明确表达"接到请求但 Worker 还没接管"，比直接返回错误更让前端能开发。

wait 端点行为：

- 每秒查 `runs.status`
- 5 分钟 = 300 次查询，PG 压力可接受（一次轮询查约 0.5ms）
- 若有人手动 UPDATE runs.status=completed（开发期调试），wait 立即返回
- 超时 504

Phase 6 替换：

- wait 改为 Redis Pub/Sub 订阅 `run:{run_id}:complete`，0 PG 轮询
- stream 改为 Redis Stream 订阅 `run:{run_id}:events`，逐事件转发到 SSE

## thread_id 生成与命名空间

| 来源 | 前缀 |
|------|------|
| 外部 API 用户传入 | 原样使用 |
| 外部 API 未传入 | `external-{agent_id}-{nanoid(12)}` |
| 沙盒 | `sandbox-{agent_id}-{user_id}-{nanoid(8)}`（由 Phase 6 实现） |
| 评估 | `eval-{scenario_id}-{nanoid(8)}`（由 eval proposal 实现） |

外部不传 thread_id 时不复用历史（每次新建），避免误污染他人会话。

## metadata_json 设计

外部端点统一注入：

```json
{
  "source": "external_api",
  "client_ip": "1.2.3.4",
  "client_ua": "Python/requests/2.x",
  "auth_method": "bearer"
}
```

字段约定：

- `source` ∈ {external_api, sandbox, eval, a2a, channel_*}
- 用户客户端字段不可覆盖（防 IP 伪装）
- `client_ip` 通过 X-Forwarded-For 取最后一跳（K8s ingress 已校验）

未来事件 / 日志 / 计费按 `source` 分桶。

## status 校验放在中间件还是 handler

| 方案 | 取舍 |
|------|------|
| 中间件统一校验 | 早拒绝，但中间件需读 agents 表 |
| Handler 内校验 | 中间件简单 |

**采纳**：中间件只校验认证（agent_id 与 token 一致），handler 内调 `RequirePublished` 校验 status。原因：

- 中间件已查 `agent_api_tokens` 或 `agents.access_key`，已隐式确认 agent 存在
- status 频繁变化（disable / archive），handler 实时查更准
- 中间件保持单一职责（只做认证）

## wait 轮询频率

| 频率 | 取舍 |
|------|------|
| 100ms | 30000 次/5 分钟，PG 压力大 |
| 500ms | 600 次，平衡 |
| 1s | 300 次，最经济 |
| 5s | 60 次，但用户体验差 |

**v0.1 占位采纳**：1s（300 次/5 分钟）。Phase 6 用 Redis Sub 后此参数无意义。

## ctx cancel 行为

客户端断连时：

- 中间件：standard 行为
- handler：检测 ctx.Done() 立即返回（不再轮询 / 不再发事件）
- runs 表已写入的 pending 行：不清理（Worker 仍可拿到执行，最终 status 落表用于审计）

异常断连不取消 run，因为：

- run 已计入配额（Phase 8）
- 用户可能用 GET /runs/{rid} 查结果
- 主动取消用 cancel 端点（Phase 7）

## 输入限制

| 字段 | 限制 |
|------|------|
| `input` 数组长度 | 暂不强限（< 1000 条够用） |
| 单条 message content 长度 | 暂不强限（DB JSONB 字段，PG 默认 1GB） |
| `thread_id` | 1-128 字符 |
| body 总大小 | 由 `bootstrap-http-server` MaxBodySize 全局限制（默认 10MB） |

未来若需要严格配额，由 `rate-limit-quota` proposal 统一处理。

## 错误响应一致性

所有错误响应统一格式（继承 `bootstrap-http-server` 的 httperr 工具）：

```json
{
  "error": "agent_disabled",
  "message": "Agent is not currently serving",
  "trace_id": "..."
}
```

不透传内部错误细节（避免泄露）。

## 与 add-rate-limit-quota 的边界

本 proposal 在中间件链留位置 `rateLimit.Middleware()`，但实现是空 passthrough。`add-rate-limit-quota` 上线后只需替换实现，路由不变。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| WebSocket | SSE 已够；WebSocket 双向通信 v0.2 评估 |
| gRPC | 内部不需要；外部 API 简单 HTTP/SSE 更通用 |
| protobuf | 同上 |
| go-sse 类库 | Gin 自带 `c.SSEvent()` 已够 |
