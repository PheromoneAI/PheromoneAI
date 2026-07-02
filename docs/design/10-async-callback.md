# D10. 异步 MCP Callback 与 Run 取消

## 10.1 问题定义

原单体架构的异步 MCP Callback 和 Run 取消都依赖**同进程内存**——`RunManager`、`bridge`、`run_agent()`、`abort_event` 全在同一个 Gateway Pod 里。pheromoneai 将 Gateway 和 Worker 拆分为独立 Pod，这两个机制都需要跨进程改造。

### 异步 MCP Callback

```
原架构（单体，工作正常）:
  MCP Server → POST callback_url → Gateway Pod
    → handle_external_event() → dispatch_external_event_run()
    → context.create_task(run_agent(...))  ← 同进程内，直接调用

pheromoneai 的问题:
  MCP Server → POST callback_url → Gateway Pod A
    但 run_agent() 在 Worker Pod B 里运行
    Gateway Pod A 没有 RunManager、没有 StreamBridge
    无法直接创建 new run
```

### Run 取消

```
原架构（单体，工作正常）:
  POST /cancel → RunManager.cancel()
    → record.abort_event.set()    ← 同进程内存
    → record.task.cancel()        ← 同进程内

pheromoneai 的问题:
  POST /cancel → Gateway Pod A
    但 RunRecord（含 abort_event）在 Worker Pod B 的内存里
    Gateway 无法跨 Pod 设置 context.Event
```

## 10.2 异步 MCP Callback 方案

### 10.2.1 核心思路

**把 inject run 当作一个普通 run，写入 `runs` 表，让 Worker 抢走执行。**

```
pheromoneai 流程:
════════

MCP Server
  │
  │ POST <callback_url>  { "result": {...} }
  ▼
Gateway Pod (任意一个)
  │
  ├─ 1. 验证 ref_token（相同，无状态 JWT）
  │     decode_ref_token(token) → {thread_id, run_id, tool_call_id, ...}
  │     验证 thread_id/run_id 与 URL 路径一致
  │
  ├─ 2. 构造 inject run
  │     build_external_event_message(result) → SystemMessage(
  │       "<external_event tool_call_id=... tool_name=... server=...>
  │        {result_json}
  │        </external_event>"
  │     )
  │
  ├─ 3. INSERT INTO runs
  │     (run_id, thread_id, status='pending',
  │      assistant_id='lead_agent' (或从 checkpoint 解析),
  │      kwargs_json={"messages": [msg], "source": "external_event"},
  │      priority=10  ← 略高于普通任务，让回调快速响应
  │     )
  │
  ├─ 4. 等待 Worker 执行（可选，取决于 wait 参数）
  │     wait=true:  轮询 runs 表直到 inject run 完成 → 返回结果
  │     wait=false: 立即返回 202 Accepted（默认）
  │
  └─ 5. 返回 202 Accepted

Worker Pod (任意一个)
  │
  ├─ fetch_and_lock_task() 抢到 inject run
  │   注意: inject run 的 thread_id 与原 run 相同
  │   如果原 run 还在 RUNNING → NOT EXISTS 子查询跳过 inject run
  │   原 run 一完成 → inject run 自动可被抢走
  │
  ├─ run_agent()
  │   ├─ eino 从 PG 加载 checkpoint → 拿到完整对话历史
  │   ├─ 追加 <external_event> SystemMessage
  │   └─ LLM 继续推理 → 看到异步工具结果 → 响应用户
  │
  └─ SSE 事件通过 Redis 推送给 Gateway → 前端
```

### 10.2.2 与原架构的关键差异

| 维度 | 原架构（单体） | pheromoneai |
|------|----|----|
| inject run 创建 | `run_manager.create_or_reject()` 内存 | `INSERT INTO runs` |
| run_agent 调用 | Gateway 内 `context.create_task()` | Worker 通过 Advisory Lock 抢走 |
| 等待原 run 完成 | `_create_or_wait_inject_run()` 轮询内存状态 | 靠 NOT EXISTS 子查询自然等待（原 run RUNNING 时 inject run 不会被抢走） |
| run_agent 执行者 | 必须在原 Gateway Pod | 任意 Worker 都可以（checkpoint 在 PG） |

### 10.2.3 ref_token 不变

JWT 的 encode/decode 保持不变。不需要改为 Redis 或数据库——无状态方案在分布式环境下同样有效：

```go
# ref_token.py — 不变
payload = {
    "thread_id": thread_id,
    "run_id": run_id,
    "tool_call_id": tool_call_id,
    "mcp_server": mcp_server,
    "tool_name": tool_name,
    "iat": now(),
    "exp": now() + 86400,    # 24 小时
}
token = jwt.encode(payload, secret, algorithm="HS256")
```

**为什么不需要改为有状态：** ref_token 的目的只是让 Gateway 验证"这个回调确实是我们发的"以及"属于哪个 run"——然后去查 runs 表找对应的 inject run。不需要在发 token 时存任何状态。

## 10.3 Run 取消方案

### 10.3.1 双通道设计

```
Gateway Pod                          Worker Pod
──────────                          ──────────

POST /cancel
  │
  ├─ 1. UPDATE runs                  ┌─ 心跳协程（每5s）
  │     SET status='interrupted',    │   SELECT status FROM runs
  │         abort_action=$action     │   WHERE run_id=$rid
  │     WHERE run_id=$rid            │   status='interrupted'
  │     (持久化真理源，兜底)           │   → record.abort_event.set() ← 通道B：兜底
  │                                  │
  ├─ 2. XADD run:{rid}:cancel       ┌─ cancel 监听协程
  │     * action interrupt           │   XREAD BLOCK 0
  │     (Stream 持久化，实时通知)      │   STREAMS run:{rid}:cancel $
  │                                  │   收到消息
  └─ 3. 202 Accepted                 │   → record.abort_event.set() ← 通道A：实时
                                     │
                                     ├─ run_agent() 检测到 abort_event
                                     │   → break from stream loop
                                     │   → set_status(interrupted)
                                     │   → 或者 rollback checkpoint
                                     │
                                     └─ bridge.publish_end(run_id)
                                         → Redis → Gateway SSE → 前端
```

### 10.3.2 为什么双通道

| | 通道 A: Redis Stream | 通道 B: 心跳 DB 查询 |
|---|---|---|
| **延迟** | <10ms | 最多 5s（心跳间隔） |
| **可靠性** | 高（Stream 持久化） | 100%（DB 是真理源） |
| **丢失场景** | Worker 刚启动还没订阅 Stream | 无 |
| **作用** | 主通道，实时响应 | 兜底通道，保证最终一致 |

**用 Stream 而不是 Pub/Sub 的原因：**

- Pub/Sub 是纯广播——订阅者不在线消息就丢了
- Stream 是持久化的——Worker 重启后可以 `XREAD ... 0` 回放

### 10.3.3 Worker 端职责约定

**run 执行 goroutine**（`execute_and_release`）：
- 接到 run 后，启动一个子 goroutine 监听 Redis Stream `run:{runID}:cancel`（通道 A，实时）
- 通过 Go `context.WithCancel` 或 channel 将取消信号传入 eino Runner 的执行上下文
- `finally` 块中：调 StreamBridge.PublishEnd、更新 `runs.status`、从 active_runs 中移除

**取消监听 goroutine**（`watchCancelStream`）：
- 循环 `XREAD BLOCK 1000 STREAMS run:{runID}:cancel $`（1s 超时，定期检查是否已取消）
- 收到消息后触发 context cancel（通知 eino Runner 停止）

**心跳 goroutine**（兜底通道 B）：
- 每 5s 批量执行 `UPDATE runs SET last_heartbeat_time = NOW() WHERE worker_id = ...`
- 同时检查各 run 的 `status` 字段：若为 `interrupted`，则触发 context cancel（兜底）

### 10.3.4 eino Runner 的取消感知

Worker 通过 Go `context` 机制向 eino Runner 传递取消信号：调用 `runner.Run(ctx, ...)` 或 `runner.Resume(ctx, ...)` 时传入可取消的 ctx，当 ctx 被 cancel 后，eino 的 adk 内部会通过 `WithCancel` 机制停止 Agent 的下一步执行。

> **注意**：eino adk 也有自己的 `adk.WithCancel()` 取消机制（返回 `AgentRunOption` 和 `AgentCancelFunc`）。pheromoneai 可优先使用 eino 原生取消：在 run 执行时注入 `cancelOpt, cancelFn = adk.WithCancel()`，收到 Redis 取消信号后调用 `cancelFn()`。

### 10.3.5 取消状态机

```
running --[cancel action=interrupt]--> interrupted (checkpoint 保留，可续跑)
running --[cancel action=rollback]---> error ("Rolled back by user", 不可续跑)
pending --[cancel]-------------------> interrupted (任务尚未开始)
interrupted --[cancel]--------------> interrupted (幂等，返回 True)
success/error/timeout --[cancel]----> (返回 False，已是终态)
```

## 10.4 两个机制的复用清单

| 组件 | 异步 Callback 用到 | Run 取消用到 |
|------|:--:|:--:|
| `runs` 表 | ✅ inject run 的创建和调度 | ✅ 取消状态的持久化（真理源） |
| Advisory Lock | ✅ Worker 抢 inject run | — |
| Redis Stream | — | ✅ `run:{rid}:cancel` 取消通知 |
| Redis Pub/Sub | — | ❌ 不用（Stream 替代） |
| 心跳协程 | — | ✅ 兜底检查 `SELECT status` |
| eino Checkpoint | ✅ 加载完整对话历史 | ✅ rollback 时恢复 |
| ref_token (JWT) | ✅ 不变 | — |
| StreamBridge | ✅ inject run 的 SSE 事件推送 | ✅ 取消后 publish_end |

**不新增任何组件。** 全部复用 已有基础设施。

## 10.5 降级策略

| 组件 | 原架构（单体） | pheromoneai |
|---|---|---|
| ref_token 生成/验证 | HS256 JWT，无状态 | 不变 |
| MCP interceptor (callback URL 注入) | 进程内拦截器 | 不变 |
| external_event 消息格式 | `<external_event>...</external_event>` SystemMessage | 不变 |
| RunManager.cancel() | 内存 abort_event + task.cancel() | Gateway 写 DB + XADD Stream → Worker 监听 |
| run_agent 取消检测 | `record.abort_event.is_set()` | `abort_event.is_set()` （来源变为 Stream/心跳） |
| rollback 机制 | `_rollback_to_pre_run_checkpoint()` | 不变 |
| SSE 取消通知 | bridge.publish_end() | 不变（通过 RedisStreamBridge） |

## 10.6 极端场景

### 场景 1: Worker 在收到取消信号前崩溃

```
Gateway: UPDATE status='interrupted' + XADD cancel → 202
Worker: 崩溃，未处理

结果:
  - runs 表 status='interrupted'（Gateway 已写入）
  - CronJob 扫描: status='interrupted' → 跳过（不是 RUNNING）
  - 用户的取消操作已被持久化，状态正确 ✅
  - 不需要恢复执行（用户就是要取消）
```

### 场景 2: 取消后立即发新消息（interrupt 模式）

```
Turn 1: POST /cancel → status='interrupted', checkpoint 保留
Turn 2: 用户发新消息 → start_run()

  新 run:
    - multitask_strategy='interrupt': 允许创建新 run
    - eino 加载 checkpoint → 续跑
    - LLM 看到历史 + 新用户消息
    ✅ 正常续跑
```

### 场景 3: MCP Server 在 inject run 执行前重复回调

```
MCP Server: POST /external-events (第一次)
  → inject run_1: INSERT (status='pending')

MCP Server: POST /external-events (第二次，同一个 tool_call_id)
  → Gateway 检查 runs 表:
    SELECT * FROM runs WHERE thread_id=$tid AND metadata->>'tool_call_id'=$tcid
    AND status IN ('pending', 'running')
  → 已存在 → 返回 409 Conflict ✅ (去重)
```

### 场景 4: 异步回调到达时原 thread 有用户新消息在执行

```
MCP Server: POST /external-events
  → Gateway 尝试创建 inject run
  → _create_or_wait_inject_run():
    SELECT COUNT(*) FROM runs WHERE thread_id=$tid AND status='running'
    → 1 (用户正在输入新消息)
  → 轮询等待，最多 30s
  → 用户 run 完成 → inject run 创建成功
  ✅ 串行化，不干扰用户操作
```

## 10.7 实施清单

| 任务 | 工作量 | 说明 |
|------|--------|------|
| **异步 Callback** | | |
| Gateway: `handle_external_event()` 改为写 runs 表 | 1h | 替换 `dispatch_external_event_run()` 的直接调用 |
| Gateway: `_create_or_wait_inject_run()` 改为查 runs 表 | 0.5h | 替换 `run_manager.create_or_reject()` 的内存操作 |
| Worker: inject run 的 `build_external_event_message()` | 0.5h | 迁到 Worker 侧（或保留在 Gateway 侧存入 kwargs_json） |
| **Run 取消** | | |
| Gateway: `cancel_run()` 改为 UPDATE + XADD | 0.5h | 替换 `RunManager.cancel()` 的内存操作 |
| Worker: `_watch_cancel_stream()` | 1h | 新增协程，监听 Redis Stream |
| Worker: 心跳协程增加 cancel 检测 | 0.5h | `SELECT status` 兜底 |
| `run_agent()`: 接受外部 `abort_event` 参数 | 0.5h | 替换 `record.abort_event` 的直接读取 |
| **测试** | | |
| 集成测试: 异步回调 → inject run → Worker 执行 → SSE | 1.5h | |
| 集成测试: 取消 → Stream 通知 → Worker 停止 | 1h | |
| 集成测试: 取消 Worker 崩溃 + 兜底恢复 | 1h | |
| 极端场景测试（重复回调、并发、超时） | 1h | |

**总计：约 1.5 天（9h）**
