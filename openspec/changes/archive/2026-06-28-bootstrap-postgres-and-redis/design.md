# Design Decisions

## PG 驱动：pgx vs lib/pq

**选 `jackc/pgx/v5`**：
- 性能：原生 binary 协议，比 lib/pq 文本协议快 30%+
- 特性：原生支持 LISTEN/NOTIFY、Copy、批量、命名参数
- 维护：lib/pq 已进入"维护模式"（PRs frozen for big changes），pgx 活跃迭代
- pgvector 集成：`pgvector/pgvector-go` 直接 wrap pgx 类型

## 不用 ORM 的理由

pheromoneai 大量使用 PostgreSQL 高级特性：
- **Advisory Lock + FOR UPDATE SKIP LOCKED**：runs 表任务队列
- **JSONB 操作符**：`@>` `->>'eval'`
- **pgvector**：`embedding <=> $1` 余弦距离
- **复杂 CTE**：A2A 调用链查询、记忆混合搜索 RRF

ORM（GORM / Ent / Bun）抽象掉这些会增加心智负担。直接 SQL + sqlc 生成类型安全代码是最佳实践。

## sqlc：类型安全 + 零运行时开销

**选 `sqlc v1.27+`**：
- 在编译期把 SQL 转成强类型 Go 函数，避免运行时反射
- 改 SQL 后 `sqlc generate` 自动更新签名，编译期发现破坏性变更
- 对比对手：
  - GORM：性能损耗大、复杂查询不直观
  - Ent：Schema-first，对动态 SQL 不友好
  - 手写 `database/sql`：缺类型安全、参数易错

**`internal/store/pg/queries/*.sql` 写 SQL，sqlc 生成 `internal/store/pg/gen/*.go`。**

## 迁移工具：golang-migrate vs goose vs Atlas

| 维度 | golang-migrate | goose | Atlas |
|------|:--------------:|:-----:|:-----:|
| 双向迁移 | ✅ | ✅ | ✅ |
| Go 库可嵌入 | ✅ | ✅ | ⚠️ 主要 CLI |
| Schema-as-code | ❌ | ❌ | ✅ |
| 社区使用率 | ⭐ 最高 | 中 | 上升 |
| 学习成本 | 低 | 低 | 高 |

**选 golang-migrate**：业界事实标准，文件式迁移最直观，可嵌入 Go 程序作为启动迁移。Atlas 的 schema-as-code 优势在 v0.1 不明显，且引入额外 DSL 学习成本。

## 文件命名约定

```
migrations/
├── 0001_init.up.sql            # 启用扩展
├── 0001_init.down.sql
├── 0002_identity_and_org.up.sql # users + user_identities + teams + team_members + agent_members + user_mappings
├── 0002_identity_and_org.down.sql
├── 0003_agents.up.sql
├── 0003_agents.down.sql
└── ...
```

**版本递增、每个迁移有 up + down、单个迁移聚焦一个主题。**

## Redis 客户端：go-redis v9 vs rueidis

| 维度 | go-redis | rueidis |
|------|:--------:|:-------:|
| 社区使用率 | ⭐ 最高 | 中 |
| 性能 | 中 | ⭐ 最高（无 GC stop-the-world） |
| API 易用度 | ⭐ 高（context-aware） | 中（builder 风格） |
| Cluster 支持 | ✅ | ✅ |
| Stream / Pub-Sub | ✅ | ✅ |
| OTel 集成 | ⭐ 官方 | ⭐ 官方 |

**选 `go-redis/v9`**：API 易用、社区熟悉度最高、文档丰富。性能差距在 pheromoneai 场景（事件流 ~100/s）不构成瓶颈。

## 连接池默认值

**PG 池大小**：`MaxConns=25`
- 经验值：大约 = `(每个进程 worker 并发) × 0.5 + 5`
- Worker 默认并发 50 → 池 ~30 够用
- Gateway 主要做 SELECT 和 INSERT，池 25 足够
- PG 单实例典型 `max_connections=100`，按 4 副本预留 → 每副本 25 安全

**Redis 池大小**：`PoolSize=10 * NumCPU`，`MinIdleConns=2`
- 对应 go-redis 默认
- 单连接复用消息（Pub/Sub 例外，需独立连接）

## SSL 模式

| 值 | 用途 |
|----|------|
| `disable` | 仅本地开发 |
| `require` | 生产最低要求 |
| `verify-ca` / `verify-full` | 严格生产（CA + hostname 验证） |

**生产 SHALL 配 `verify-full`**，K8s Secret 注入证书。配置校验时校验 env=prod 不允许 disable。

## statement_timeout 强制设置

PG 连接级别 `SET statement_timeout = 30000`（30s），避免业务代码意外触发长事务拖垮 DB。Worker 执行 LLM 调用不通过 PG，PG 操作都在毫秒级，30s 是安全上限。

`internal/store/pg/client.go` 在 `BeforeAcquire` 钩子里设置：
```go
pool.Config().BeforeAcquire = func(ctx context.Context, conn *pgx.Conn) bool {
    _, err := conn.Exec(ctx, "SET statement_timeout = $1", int(cfg.StatementTimeout.Milliseconds()))
    return err == nil
}
```

## Ping 与启动校验

启动时 SHALL 校验：
1. PG: `Ping(ctx)` 通过
2. PG: pgvector 扩展存在（业务需要 1536 维向量字段）
3. Redis: `Ping(ctx)` 通过
4. Redis: server version >= 7.0（XADD MAXLEN ~ 语法需 6.2+，Streams 持久化优化需 7.0+）

校验失败 → `os.Exit(1)`，不允许"裸跑"。

## 不引入的库

| 库 | 暂不引入原因 |
|----|-------------|
| GORM / Ent / Bun | 见"不用 ORM 的理由" |
| `database/sql` 包 | pgx native API 性能更高，不走 `sql.DB` 桥接 |
| sqlx | sqlc 更现代 |
| Atlas | 暂不引入 Schema-as-code，由 golang-migrate 已满足 |
