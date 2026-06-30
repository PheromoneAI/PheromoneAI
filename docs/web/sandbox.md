# 沙盒 SSE 协议

沙盒测试（TestTab）通过 `POST /api/agents/:name/sandbox/runs/stream` 与 Agent 对话，响应是 SSE 流。

## 与外部 SSE 的区别

| | 沙盒（TestTab） | 外部 API |
|---|---|---|
| 端点 | `POST /api/agents/:name/sandbox/runs/stream` | `POST /api/v1/agents/:id/runs/stream` |
| 鉴权域 | admin JWT | Bearer / HMAC |
| 鉴权方式 | Authorization header | Authorization header |
| 配额 | 不消耗 | 消耗（QuotaMiddleware） |
| 记忆 | 不写入 | 写入 |
| thread_id | 强制 `sandbox-` 前缀 | 任意 |

沙盒不消耗 Agent API 配额、不写入用户记忆（metadata.sandbox=true，Worker 跳过配额核账 + 记忆 hook）。

## 客户端实现

浏览器 `EventSource` 只能 GET 且无法注入 header，沙盒是 POST + Authorization header，因此**不走 useSSE（EventSource）**，用 `fetch + ReadableStream + TextDecoder` 解析 SSE 帧（见 `web/src/hooks/useAgentEvents.ts`）。

```typescript
const resp = await fetch(`/api/agents/${name}/sandbox/runs/stream`, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${jwt}` },
  body: JSON.stringify({ input: [{ role: 'user', content: text }], thread_id }),
});
const reader = resp.body.getReader();
// 按 SSE 规范解析：行缓冲，空行触发一帧；event:/data:/id: 前缀
```

## 请求体

```json
{
  "input": [{ "role": "user", "content": "你好" }],
  "thread_id": "sandbox-xxxx"  // 可选，未传后端生成；强制 sandbox- 前缀
}
```

## SSE 事件流

后端 `streambridge.FormatSSEFrame` 推具名帧（`event: <type>\ndata: <json>\n\n`）：

| 事件 | data 形状 | 说明 |
|------|----------|------|
| `pending` | `{run_id}` | 初始帧，run 已创建 |
| `token` | `{content, seq}` | 流式 token，渐进追加到 assistant 气泡 |
| `thinking` | `{content, seq}` | 推理过程，灰色斜体 |
| `tool_call` | `{tool, ..., seq}` | 工具调用，折叠卡片 |
| `tool_result` | `{tool, content, seq}` | 工具结果 |
| `error` | `{error, seq}` | 运行出错 |
| `interrupt` | `{data, seq}` | 中断（HITL / cancel） |
| `end` | `{status, output, duration_ms, input_tokens, output_tokens, total_tokens, seq}` | 终态，收到后关闭流 |

## 状态机

```
idle → sending(POST) → receiving(SSE 流) → completed(收到 end) → idle
```

receiving 中可调 `POST /api/threads/:tid/runs/:rid/cancel`（action=interrupt）取消运行。

## 重连

v0.1 沙盒单次 POST + 流式响应，不支持 Last-Event-ID 重连（断流需重发）。外部 SSE（`/api/v1/agents/:id/runs/stream`）支持 Last-Event-ID 续传，410 event_log_expired 时 fallback REST 查最终结果。
