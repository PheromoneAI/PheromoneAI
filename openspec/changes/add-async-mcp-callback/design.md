# Design Decisions

## ref_token 无状态设计

ref_token 是 JWT，含完整 thread_id + run_id + tool_call_id + 时间戳。Gateway 验签后不查数据库 / 不查 Redis，完全无状态。

优势：
- Gateway 多副本横向扩展无状态保持
- 验签 < 1ms（vs DB 查询 ~5ms）
- 不需要 token store / 不需要清理过期 token

权衡：token 一旦签发，24h 内无法撤回（用户取消 run 后 callback 仍能继续）。但已有 thread 内幂等检查（status='running' → 409），实际影响小。

## 24h 过期 vs 永不过期

| 选择 | 取舍 |
|------|------|
| 永不过期 | 简单，但泄露后永久有效 |
| 1h | 长任务可能超时（spec 提到审核可能 > 1h）|
| 24h | 平衡 |
| 7d | 攻击面长 |

**采纳**：24h。覆盖 99% 业务场景；超长任务（> 24h）由 MCP server 主动通知用户中断重发。

## 重复回调去重策略

```sql
-- 检查同 thread 内当前是否有针对此 tool_call_id 的进行中 run
SELECT 1 FROM runs
WHERE thread_id = $1
  AND metadata_json->>'tool_call_id' = $2
  AND status IN ('pending', 'running')
LIMIT 1
```

为何用 tool_call_id 而非 run_id：

- run_id 是回调 ref_token 中的"原 run"
- 原 run 可能已结束（异步特点）
- tool_call_id 才是异步任务的唯一标识

为何用 metadata_json 索引：

- 不创建 tool_call_id 列（少改表）
- 用 PG JSONB GIN 索引（add-schema-runs-and-runtime 提供）

加速：

```sql
CREATE INDEX ix_runs_metadata_tool_call ON runs USING gin ((metadata_json->'tool_call_id'));
```

实际查询很快（一个 thread 内 run 数 < 1000）。

## "已成功处理" vs "还在处理"

```
SELECT status FROM runs
WHERE thread_id = $1 AND metadata_json->>'tool_call_id' = $2
ORDER BY created_at DESC LIMIT 1
```

返回 status：

| status | 行为 |
|--------|------|
| 不存在 | 走 INSERT inject run 正常流程 |
| pending / running | 409 callback_already_inflight |
| success | 200 `{status: "already_processed"}` |
| failed / cancelled | 走 INSERT inject run（让 Agent 重试） |

注意：failed / cancelled 时让 callback 继续 INSERT 新 inject run，避免 MCP 重试时被静默丢弃。

## inject run priority

| 维度 | 普通 run | inject run |
|------|---------|-----------|
| 来源 | 外部 API / 沙盒 | callback handler |
| priority | 0 | 10 |
| metadata.source | external_api / sandbox | external_event |

priority 让同时多任务排队时 inject run 抢先。但 NOT EXISTS 子查询仍保证 thread 内串行（不会插队同 thread 已运行 run）。

## thread 内并发的真实场景

```
T0: Agent 调 audit_publish 工具 → Worker XADD callback_url 给 MCP server
T1: 原 run 结束（status=success），用户看到"已提交审核"
T2: 用户继续发新消息 → 新 run 写 pending
T3: Worker 抢新 run，开始执行
T4: MCP server 完成审核 → callback Gateway
T5: Gateway INSERT inject run (status=pending, priority=10)
T6: 新 run（T3）仍 running → Worker FetchAndLock 跳过 inject
T7: 新 run 完成 → Worker 抢 inject run → eino Resume → Agent 看到 external_event → 回复"审核已通过"
```

整个流程无锁、无协调，纯靠 PG `runs` 表队列 + Advisory Lock 解决。

## external_event 消息形式

为什么 SystemMessage 而非 UserMessage：

- 是平台主动注入，不是用户输入
- eino agent 区分 system / user / assistant / tool；system 角色用于"系统级提示"
- LLM 训练数据中 system message 通常代表"环境信息"，符合 external_event 语义

为什么 XML-like tag 包裹：

- 让 LLM 容易识别这是"工具返回"而非用户输入
- tool_call_id / tool_name / server 等字段直接可见
- Markdown 也可，但 XML 更结构化

## wait=true 的延迟

占位轮询 200ms：

```go
for {
    select {
    case <-ctx.Done(): return
    case <-time.After(200 * time.Millisecond):
        status := store.GetRunStatus(injectRunID)
        if terminal(status) { return resp }
        if time.Since(start) > 60s { return 504 }
    }
}
```

未来用 Subscriber 替换（同 RunWait 的演进路径）。

为何 60s 超时：

- 长任务 callback 由 MCP server 决定何时回调，不应阻塞 callback HTTP 连接
- 60s 已足够同步场景（Agent 处理 external_event 通常 < 30s）

## 不鉴权的 callback 端点

```go
v1Callback := r.Group("/api/v1/callbacks/mcp")
v1Callback.Use(rateLimit.Middleware())   // 占位
// 不加 Authenticator
v1Callback.POST("/:thread_id/:run_id", callbackH.MCPCallback)
```

为何不加 Authenticator：

- MCP server 通常是外部第三方服务，没法分发 AK/SK
- ref_token 已是足够的"持有令牌"（持有者证明来自 Worker 已注入）
- 限流是必备的（防止滥用 / 试探）

## callback URL 模板

```
{gateway_base_url}/api/v1/callbacks/mcp/{thread_id}/{run_id}?ref_token={signed_jwt}
```

`gateway_base_url` 配置：

- 本地：`http://localhost:8080`
- K8s：`https://api.example.com`（外部域名）
- 通过 K8s ingress + TLS 暴露给 MCP server

不在 URL 中带敏感参数（其他参数用 body）。

## MCP server 端约定

MCP server 看到工具参数中有 `callback_url`（参数名由 `callback_param_name` 决定，默认 `callback_url`）：

1. 启动后台任务
2. 立即返回工具调用结果（如 `{task_id: "..."}`）—— 让 Agent 知道任务已提交
3. 任务完成后 POST callback_url 带最终结果

整个过程对 Agent 透明（Agent 只看到工具立即返回 + 后续异步消息）。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| 自定义 JWT 库 | 已有 golang-jwt/v5（add-crypto-and-jwt-utilities）|
| Webhook signing 库（svix）| ref_token 是 JWT 已够 |
| async task queue 库 | 用 PG runs 表 + advisory lock 已够 |
