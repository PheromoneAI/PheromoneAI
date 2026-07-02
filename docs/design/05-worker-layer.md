# D5. Worker 层设计

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 5.1 Worker 的定位

```
Worker = 无状态 eino Agent 并发执行单元

单个 Worker 通过 goroutine 并发执行多个任务（默认 50-100 个），
LLM 调用是 IO 等待型操作，goroutine 在等待 API 返回时自动切换。

边界:
  输入:  PostgreSQL (Advisory Lock + FOR UPDATE → 原子抢任务)
  输出1: PostgreSQL (批量 UPDATE → 心跳 + 状态)
  输出2: Redis      (XADD + PUBLISH → 事件流)

不负责:
  - HTTP 请求处理      → Gateway
  - SSE 连接管理       → Gateway
  - 用户认证/授权      → Gateway (Worker 只信任 runs 表中的数据)
  - 跨 Worker 协调     → DB Advisory Lock 天然协调
```

## 5.2 核心数据结构

### 5.2.1 runs 表 (扩展字段)

```sql
-- 扩展字段（原版来自 eino）
ALTER TABLE runs ADD COLUMN worker_id VARCHAR(128);           -- 当前执行的 Worker 标识
ALTER TABLE runs ADD COLUMN last_heartbeat_time TIMESTAMPTZ;  -- 最后心跳时间
ALTER TABLE runs ADD COLUMN priority INTEGER DEFAULT 0;       -- 优先级

-- A2A 扩展
ALTER TABLE runs ADD COLUMN caller_agent_id VARCHAR(64);     -- A2A 调用方 Agent
ALTER TABLE runs ADD COLUMN caller_run_id VARCHAR(64);       -- A2A 调用方 run
ALTER TABLE runs ADD COLUMN a2a_session_id VARCHAR(64);      -- A2A session
```

### 5.2.2 状态机

```
         POST /runs/stream
         ────────────────►  PENDING ──┬── Worker 抢到
                                      │
                               Worker Advisory Lock + FOR UPDATE
                                      │
                                      ▼
                                  RUNNING ──┬── 正常完成 ──► SUCCESS
                                      │     ├── 超时 ────► TIMEOUT(PENDING)
                                      │     ├── Worker 死 ─► TIMEOUT(PENDING)
                                      │     └── 取消 ────► CANCELLED
                                      │
                                  ERROR (不可恢复错误)
                                  INTERRUPTED (HITL 中断等待)
```

## 5.3 Worker 主循环

```go
// internal/worker/pool.go

type Pool struct {
    concurrency int              // 最大并发数
    sem         chan struct{}    // 信号量
    store       store.RunStore
    publisher  *redis.Publisher
    runner     *Runner
}

func (p *Pool) Run(ctx context.Context) error {
    p.sem = make(chan struct{}, p.concurrency)
    
    for {
        select {
        case <-ctx.Done():
            return ctx.Err()
        default:
        }
        
        p.sem <- struct{}{}  // 获取槽位
        
        go func() {
            defer func() { <-p.sem }()  // 释放槽位
            p.runOne(ctx)
        }()
    }
}

func (p *Pool) runOne(ctx context.Context) {
    // 1. 原子抢任务
    run, err := p.store.FetchAndLock(ctx, p.workerID)
    if err == store.ErrNoTask {
        time.Sleep(200 * time.Millisecond)
        return
    }
    
    // 2. 执行
    p.runner.Execute(ctx, run)
}
```

## 5.4 Advisory Lock 抢任务

```go
// internal/store/pg/runs.go

func (s *RunStore) FetchAndLock(ctx context.Context, workerID string) (*Run, error) {
    tx, _ := s.db.Begin(ctx)
    defer tx.Rollback(ctx)
    
    // 1. 获取 Advisory Lock（thread 级互斥）
    var run Run
    err := tx.QueryRow(ctx, `
        WITH next_task AS (
            SELECT run_id FROM runs
            WHERE status = 'pending'
              AND NOT EXISTS (
                  SELECT 1 FROM runs AS r2
                  WHERE r2.thread_id = runs.thread_id
                    AND r2.status = 'running'
              )
            ORDER BY priority DESC, created_at
            LIMIT 1
            FOR UPDATE SKIP LOCKED
        )
        UPDATE runs SET
            status = 'running',
            worker_id = $1,
            last_heartbeat_time = NOW()
        FROM next_task
        WHERE runs.run_id = next_task.run_id
        RETURNING runs.*
    `, workerID).Scan(...)
    
    if err == pgx.ErrNoRows {
        return nil, store.ErrNoTask
    }
    
    tx.Commit(ctx)
    return &run, nil
}
```

## 5.5 eino Agent 执行

Worker 通过以下步骤执行一个 run：

1. **加载 Agent 配置**：查 `agents` 表获取 `model_name`（即 `team_models.id`）、`tool_groups`、`skills`、`mcp_servers` 等字段。
2. **加载模型**：用 `agents.model_name` 查 `team_models` 表，获取 `api_key_encrypted` 和 `model_name`，解密后初始化对应的 `model.BaseChatModel` 实现（如 Anthropic Provider）。
3. **加载工具和 Skill**：按 Agent 配置的 `tool_groups` 过滤工具列表；按 `agent_skills` 关联关系加载对应 SKILL.md 文件（通过 eino `adk/middlewares/skill` Backend 接口）。
4. **构建 Agent**：调用 `adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{Model: model, ToolsConfig: ..., Instruction: soulMD, ...})` 构建 Agent 实例。
5. **构建 Runner**：调用 `adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, CheckPointStore: pgStore})` 创建 Runner，其中 `pgStore` 是 pheromoneai 自实现的 PostgreSQL CheckpointStore。
6. **执行**：
   - 新 run（无 checkpoint）：`runner.Run(ctx, input.Messages)`
   - 续跑（有 checkpoint，thread_id 已存在）：`runner.Resume(ctx, run.ThreadID)`（eino 自动从 CheckpointStore 加载上次状态）
   - 两者均返回 `*adk.AsyncIterator[*adk.AgentEvent]`
7. **消费事件**：循环调用 `iter.Next(ctx)` 获取 `*adk.AgentEvent`，从 `event.Output.MessageVariant` 中提取流式 token 或完整消息，通过 `publisher.Publish()` 写入 Redis。
8. **更新状态**：执行完毕后更新 `runs.status = 'success'`，存储最终 AI 消息。

```go
// internal/worker/runner.go — 接口约定（非完整实现）

type Runner struct {
    modelProvider model.LLMProvider    // pheromoneai 自定义 Provider 包装接口
    toolRegistry  *agent.ToolRegistry
    skillBackend  skill.Backend        // eino adk/middlewares/skill Backend 接口
    mcpClients    map[string]*mcp.Client
    cpStore       adk.CheckPointStore  // pheromoneai 自实现的 PostgreSQL CheckpointStore
    publisher     *redis.Publisher
    store         store.RunStore
}

// Execute 执行单个 run，对外暴露的接口签名
func (r *Runner) Execute(ctx context.Context, run *Run) error
```

## 5.6 批量心跳

```go
// internal/worker/heartbeat.go

func (p *Pool) heartbeatLoop(ctx context.Context) {
    ticker := time.NewTicker(5 * time.Second)
    defer ticker.Stop()
    
    for range ticker.C {
        p.store.BatchUpdateHeartbeat(ctx, p.workerID)
    }
}

// SQL: UPDATE runs SET last_heartbeat_time = NOW()
//      WHERE worker_id = $1 AND status = 'running'
```

## 5.7 CronJob：超时巡检

```
K8s CronJob, 每分钟执行一次:
  SELECT run_id FROM runs
  WHERE status = 'running'
    AND last_heartbeat_time < NOW() - INTERVAL '30 seconds';

  → UPDATE runs SET status = 'pending', worker_id = NULL
    WHERE run_id IN (...);
  → 超时任务重置为 PENDING，其他 Worker 重新抢走
```

## 5.8 断点续传

eino 的 CheckpointStore 机制自动处理状态持久化。pheromoneai 实现 `adk.CheckPointStore` 接口（`Get/Set` 方法），底层存储为 PostgreSQL `checkpoints` 表。

```
Worker Pod 被 Kill:
  1. K8s 发送 SIGTERM → Worker 停止抢新任务
  2. eino Runner 在每个节点执行后自动写入 CheckpointStore（PostgreSQL）
  3. 30s 后 CronJob 将 orphan run 重置为 PENDING
  4. 新 Worker 抢到任务 → runner.Resume(ctx, threadID)
     → eino 自动从 CheckpointStore 加载上次写入的 checkpoint → 从上次中断处继续
```
