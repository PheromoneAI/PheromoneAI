# SSE 端点与客户端接入

pheromoneai 的实时执行事件通过 Server-Sent-Events（SSE）下发。三个端点共用同一套转发逻辑（`internal/gateway/sse.ServeSSE`）：订阅 Redis Stream → 转 SSE 帧 → 15s 心跳保活 → end 帧关闭。

## 端点

| 端点 | 进程 | 鉴权 | 用途 |
|------|------|------|------|
| `POST /api/v1/agents/:id/runs/stream` | gateway | Bearer / HMAC | 外部客户端流式执行 |
| `POST /api/v1/agents/:name/sandbox/runs/stream` | admin | JWT + `RequireAgentRole(admin,write)` | Web 沙盒测试（draft/disabled 亦可） |
| `GET /api/threads/:tid/runs/:rid/join` | admin | JWT + run 反查 agent 角色（read+） | Web 重连 / 多设备同步 |

## 事件帧格式

每一帧遵循 SSE 规范：

```
id: <entry_id>          # 仅真实 Redis Stream 事件携带；合成事件（PG 兜底）省略
event: <type>           # pending | token | thinking | tool_call | tool_result | interrupt | error | end
data: <json line>       # 多行 data 按 SSE 规范拆成多个 data: 前缀
                        # 空行结束一帧
```

- `pending`：流开始立即发送一次，`data: {"run_id":"run-xxx"}`。沙盒/外部端点发；join 不发。
- `token`：LLM 增量输出，`data: {"delta":"..."}`。
- `thinking`：推理过程（若开启）。
- `tool_call` / `tool_result`：工具调用与返回。
- `end`：run 终态，`data: {"status":"success|failed|cancelled","output":...,"total_tokens":N}`。收到后连接关闭。
- 心跳：每 15s 一行 `: heartbeat\n\n`（SSE 注释行，浏览器 `onmessage` 不触发）。

## 重连与 Last-Event-ID

EventSource 自动重连时会携带 `Last-Event-ID` 请求头（最近收到的 `id`）。Gateway 据此从该 entry 之后续传，不重发已送达事件。

```
Last-Event-ID: 0-5
```

## 410 Gone：事件日志过期

Redis Stream 保留 1 小时（TTL）。若 `Last-Event-ID` 指向的事件已过期（Stream key 不存在），Gateway 在升级 SSE **之前**返回：

```json
HTTP/1.1 410 Gone
{"error":"event_log_expired","message":"...","trace_id":"..."}
```

客户端应回退到 REST 拉取最终结果：
- 外部：`GET /api/v1/agents/:id/runs/:rid`
- 内部：`GET /api/threads/:tid/runs/:rid`（v0.2 提供）

空 `Last-Event-ID`（首次订阅）永不触发 410——从 `0-0` 起读。

## 客户端示例

### JavaScript（浏览器 EventSource）

```js
const es = new EventSource(
  '/api/agents/my-agent/sandbox/runs/stream',
  { /* POST 不被 EventSource 原生支持；沙盒/外部 stream 用 fetch + ReadableStream */ }
);
```

> EventSource 仅支持 GET。`runs/stream` 是 POST，需用 `fetch` + 手动解析 SSE 流，或用 `@microsoft/fetch-event-source` 等库。join 端点是 GET，可直接用 EventSource。

```js
import { fetchEventSource } from '@microsoft/fetch-event-source';

await fetchEventSource('/api/v1/agents/agent-1/runs/stream', {
  method: 'POST',
  headers: { 'Authorization': 'Bearer agt-...', 'Content-Type': 'application/json' },
  body: JSON.stringify({ input: [{ role: 'user', content: '你好' }] }),
  onmessage(ev) {
    switch (ev.event) {
      case 'pending':  console.log('run', ev.data); break;
      case 'token':    processChunk(JSON.parse(ev.data).delta); break;
      case 'end':      console.log('done', JSON.parse(ev.data)); es.close(); break;
    }
  },
  onerror(err) { /* 库会自动重连并带 Last-Event-ID */ }
});
```

### Python（httpx-sse）

```python
import httpx
from httpx_sse import connect_sse

with httpx.stream("POST",
    "https://api.pheromoneai.example.com/api/v1/agents/agent-1/runs/stream",
    headers={"Authorization": "Bearer agt-..."},
    json={"input": [{"role": "user", "content": "你好"}]},
) as resp:
    for sse in connect_sse(resp):
        if sse.event == "token":
            print(sse.json()["delta"], end="", flush=True)
        elif sse.event == "end":
            print("\n", sse.json())
            break
```

### curl

```bash
curl -N -X POST https://api.pheromoneai.example.com/api/v1/agents/agent-1/runs/stream \
  -H "Authorization: Bearer agt-..." \
  -H "Content-Type: application/json" \
  -d '{"input":[{"role":"user","content":"你好"}]}'
```

`-N` 禁用 curl 缓冲，逐帧打印。重连时加 `-H "Last-Event-ID: 0-5"`。

## 响应头

| 头 | 值 | 作用 |
|----|----|------|
| `Content-Type` | `text/event-stream` | SSE 标识 |
| `Cache-Control` | `no-cache` | 禁代理缓存 |
| `Connection` | `keep-alive` | 长连接 |
| `X-Accel-Buffering` | `no` | 告知 nginx 不缓冲（每帧直发） |

## 错误处理

| 场景 | 行为 |
|------|------|
| 认证失败 / agent 禁用（外部） | 升级前：标准 JSON 401/403 |
| `Last-Event-ID` 过期 | 升级前：410 `event_log_expired` JSON |
| SSE 流期间错误 | 已升级无法回 JSON：发 `event: error\ndata: {"error":"...","trace_id":"..."}` 后关闭 |
| 客户端断连 | 立即关闭订阅；runs 行保留，Worker 继续执行 |
