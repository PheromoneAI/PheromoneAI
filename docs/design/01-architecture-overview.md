# D1. 架构总览

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 1.1 架构全景

```
                            ┌─────────────────────────┐
                            │     React + TS 前端       │
                            │     (SSE 消费者)          │
                            └────────────┬────────────┘
                                         │ HTTP/SSE
                                         ▼
┌────────────────────────────────────────────────────────────────────┐
│                        Gateway (Go)                                 │
│                                                                     │
│  职责:                                                              │
│  - 接收 HTTP/SSE/Webhook 请求                                       │
│  - OIDC 认证 + JWT 鉴权 + RBAC (Team/Agent 双层)                     │
│  - 幂等写入 runs 表 (status='pending')                               │
│  - 订阅 Redis → SSE 推送给前端                                       │
│  - 对外 API (/api/v1/agents/{id}/runs/*)                            │
│                                                                     │
│  无状态，可水平扩展 2-5 副本。不执行 Agent 逻辑。                      │
└──────────────────────────┬─────────────────────────────────────────┘
                           │
                           ▼
┌────────────────────────────────────────────────────────────────────┐
│                     PostgreSQL                                      │
│                                                                     │
│  - runs 表 = 任务队列 (Advisory Lock 实现 thread 级互斥)              │
│  - eino Checkpoint (断点续传)                                        │
│  - 所有业务表: teams, agents, memories, tokens, channels...          │
└──────────────────────────┬─────────────────────────────────────────┘
                           │ Advisory Lock + FOR UPDATE
                           ▼
┌────────────────────────────────────────────────────────────────────┐
│                      Worker (Go + eino)                             │
│                                                                     │
│  - 协程池并发执行 (goroutine, 每 Pod 默认 50-100 并发)               │
│  - Advisory Lock + FOR UPDATE 原子抢任务                             │
│  - eino Graph 编排 Agent 执行                                        │
│  - 批量心跳写 runs 表，事件写 Redis                                   │
│                                                                     │
│  无状态，可扩缩容 3-10 副本                                          │
└──────────────────────────┬─────────────────────────────────────────┘
                           │
                           ▼
┌────────────────────────────────────────────────────────────────────┐
│                        Redis                                        │
│                                                                     │
│  - Stream (事件持久化 + 断线重连回放)                                 │
│  - Pub/Sub (实时事件推送)                                            │
│  - Sorted Set (记忆提取防抖队列)                                      │
└────────────────────────────────────────────────────────────────────┘
```

## 1.2 组件交互矩阵

```
              ┌─────────┬──────────┬───────────┬──────────┐
              │Gateway  │ Worker   │ PostgreSQL│ Redis    │
┌─────────────┼─────────┼──────────┼───────────┼──────────┤
│ Gateway     │    -    │ 无直接   │ INSERT    │ SUBSCRIBE│
│             │         │ 交互     │ SELECT    │ XREAD    │
├─────────────┼─────────┼──────────┼───────────┼──────────┤
│ Worker      │ 无直接  │    -     │ SELECT..  │ XADD     │
│             │ 交互    │          │ UPDATE    │ PUBLISH  │
└─────────────┴─────────┴──────────┴───────────┴──────────┘
```

**关键设计：Gateway 和 Worker 之间没有直接网络通信。** PostgreSQL (任务分发) + Redis (事件推送) 完全解耦。

## 1.3 一次请求的完整路径

```
 1. 前端 POST /api/threads/{id}/runs/stream   (带 JWT)
 2. Gateway 认证 → RBAC 检查 → INSERT runs (status='pending') → 返回 {run_id}
 3. 前端 GET /api/threads/{id}/runs/{rid}/join (SSE)
 4. Gateway SUBSCRIBE Redis run:{rid}:notify
 5. Worker Advisory Lock + FOR UPDATE 抢到任务
 6. Worker UPDATE runs SET status='running', worker_id='wx-3'
 7. Worker eino Graph 开始执行
 8. Worker 每 token: Redis XADD + PUBLISH
 9. Gateway 收到 Pub/Sub → XREAD Stream → SSE frame → 前端 (打字机效果)
10. Worker 每 5s: UPDATE runs SET last_heartbeat_time=now()
11. Worker 完成: UPDATE runs SET status='success' + PUBLISH __end__
12. Gateway 收到 __end__ → SSE event: end → 关闭连接
```

## 1.4 四层架构 + 组织层

```
0. 组织层 (Team)
   - Agent 的归属容器
   - Team RBAC: Owner / Admin / Member
   - 详见 requirements/02-product-model.md

1. Gateway 层 (Go net/http 或 gin)
   - 认证鉴权 (OIDC + JWT + RBAC)
   - runs 表写入
   - SSE 出口

2. 数据层 (PostgreSQL)
   - runs 表 = 任务队列
   - eino Checkpoint
   - 业务表 (teams, agents, models, memories...)

3. Worker 层 (Go + eino)
   - goroutine 并发执行
   - Advisory Lock 抢任务
   - 心跳 + 事件推送

4. 事件总线层 (Redis)
   - Stream 持久化
   - Pub/Sub 实时推送
   - Sorted Set 防抖队列
```

## 1.5 技术栈一览

| 层 | 技术 |
|----|------|
| 前端 | React 18 + TypeScript + Vite |
| Gateway | Go + gin/echo + JWT (go-oidc) |
| Worker | Go + eino (CloudWeGo) |
| 数据库 | PostgreSQL 16 + pgvector |
| 缓存/事件 | Redis 7 |
| 部署 | Kubernetes + Helm |
| 监控 | Prometheus + Grafana + Loki |
| 日志 | slog (Go 标准库) → Loki |
| CI/CD | GitHub Actions |
