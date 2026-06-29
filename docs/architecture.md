# 架构：Worker 数据流

> 补充 `openspec/ARCHITECTURE.md` 的 4 进程拆分，聚焦 Worker（eino 执行引擎）的端到端数据流。

## Worker 在 4 进程中的位置

```
                ┌──────────┐   pending run   ┌──────────────────────┐
  Gateway ────▶ │  runs    │ ◀────────────── │  Worker (eino engine)│
  (SSE/API)     │ (PG)     │   FetchAndLock  │  :8090 /health /metrics│
     ▲          └────┬─────┘                 └──────────┬───────────┘
     │               │ run_events                        │ Publish(token/.../end)
     │               │ (终态批量)                         ▼
     │ Subscribe     │                          ┌──────────────────┐
     │ (Stream+PubSub)                          │  Redis StreamBridge│
     └──────────────────────────────────────────│  run:{id}:stream  │
                                                │  run:{id}:cancel  │
                                                │  run:{id}:status  │
                                                └──────────────────┘
```

- **Gateway** 写 pending `runs` 行（stream/wait 入口），订阅 StreamBridge 把事件转 SSE。
- **Worker** 轮询 `runs` 抢 pending → 跑 eino Agent → 事件经 StreamBridge 推 → 终态写 `runs` + `run_events`。
- **无直接网络通信**：Gateway/Worker 严格分离，只通过 PG（runs 表）+ Redis（StreamBridge）解耦。

## 单个 run 的执行数据流

```
                      ┌─────────────────────────────────────────────────────┐
                      │  Pool.Run 主循环（信号量 concurrency）                 │
                      └──────────────┬──────────────────────────────────────┘
                                     │ FetchAndLock(workerID)
                                     ▼
   ┌───────────────────────────────────────────────────────────────────────┐
   │  Runner.Execute(run)                                                   │
   │                                                                        │
   │  1. GetAgentByID ──────────────▶ agents 表（status / soul / model_name）│
   │  2. status 校验（sandbox 例外）                                          │
   │  3. LoadEinoModel ─────────────▶ team_models + crypto 解密 → eino ChatModel│
   │  4. LoadCapabilities ──────────▶ tool_groups/skills/mcp → eino Tools    │
   │  5. adk.NewChatModelAgent(SOUL + ChatModel + Tools + ModelRetryConfig)  │
   │  6. SubscribeCancel(runID) ───▶ run:{id}:cancel ──▶ cancel 本地 ctx     │
   │  7. adk.NewRunner(CheckPointStore=PG, EnableStreaming)                  │
   │  8. runner.Run(messages, WithCheckPointID(thread_id))                   │
   │       │                                                                 │
   │       ▼  AsyncIterator[*AgentEvent]                                     │
   │  ┌──────────────────────────────────────────────────────────────────┐  │
   │  │ eventConverter: AgentEvent → StreamEvent(token/thinking/tool_*/..)│  │
   │  │   + seq 单调递增                                                  │  │
   │  └────────────┬─────────────────────────────────────────────────────┘  │
   │               │ Publish(runID, type, data)                              │
   │               ▼                                                         │
   │       Redis StreamBridge (20ms 微批量 → XADD stream + PUBLISH notify)   │
   │               │                                                         │
   │  9. UpdateRunStatus(success/failed/cancelled) WHERE status='running'    │
   │     + PublishEnd(endData)                                               │
   │     + BatchInsertRunEvents(runID, thread_id, events[])  ◀── CopyFrom    │
   │     + (cancel) CancelRunningRun 兜底                                    │
   └───────────────────────────────────────────────────────────────────────┘
```

### 关键解耦点

| 通道 | 载体 | 方向 | 用途 |
|------|------|------|------|
| 任务分发 | `runs` 表（pending→running） | Gateway→Worker | Gateway 写 pending，Worker FetchAndLock 抢 |
| 事件推流 | Redis Stream `run:{id}:stream` | Worker→Gateway | token/thinking/tool/end 事件（1h TTL，断线重连） |
| 即时唤醒 | Redis Pub/Sub `run:{id}:notify` | Worker→Gateway | 通知 Subscriber XREAD 新事件 |
| 取消信号 | Redis Pub/Sub `run:{id}:cancel` | Gateway→Worker | cancel 一个在跑的 run（无 Stream 副本） |
| 终态标记 | Redis `run:{id}:status` = "ended" | Worker→Gateway | 迟到的 Subscriber 检测 run 已结束 |
| 审计落库 | `run_events` 表 | Worker→PG | 终态批量 flush（Stream 是短期，run_events 长期） |
| 断点续跑 | `checkpoints` 表（migration 0010） | Worker↔eino | adk CheckPointStore，id=thread_id |

### 状态机（runs.status）

```
pending ──FetchAndLock──▶ running ──UpdateRunStatus──▶ success
                              │                   ├──▶ failed
                              │                   ├──▶ cancelled  (cancel 信号 / 兜底)
                              │                   └──▶ timeout    (Phase 10 cronjob 巡检)
                              │
                              └──(心跳超时, Phase 10)──▶ pending/failed (重置)
```

`UpdateRunStatus` 带 `WHERE status='running'`：cancel/timeout 已翻走 run 时，UPDATE 0 行不报错（防覆盖）。

## 横向扩展

- **多 Worker 副本**：`SKIP LOCKED` 让副本各自抢不同 run 不阻塞；同 thread 互斥保证对话顺序。
- **Worker ID**：K8s Pod 名（`HOSTNAME`）盖在 `runs.worker_id`，心跳按 worker_id 批量刷新，cronjob 按 worker_id 巡检。
- **优雅停机**：SIGTERM → 停止抢新任务 → `wg.Wait()`（最长 `shutdown_timeout_seconds`）→ 关 Publisher/Subscriber/PG/Redis → exit 0。超时未结束的 in-flight run 由心跳巡检 cronjob 重置。
