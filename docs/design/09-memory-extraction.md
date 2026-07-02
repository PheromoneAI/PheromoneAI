# D9. 记忆提取与分布式防抖

## 9.1 问题定义

最初的记忆提取队列是**进程内 `list` + `threading.Timer`**，`MemoryUpdateQueue` 在每个 Pod 中独立运行：

```
原: Pod A                             Pod B
     ─────                             ─────
     _queue: [ctx_user1, ctx_user2]    _queue: [ctx_user1, ctx_user3]
     _timer: Timer(30s)                _timer: Timer(30s)
     
     ↓ Timer触发, 提取user1记忆         ↓ Timer触发, 也提取user1记忆
     ↓ 写入 memory.json                ↓ 写入 memory.json  ← 写冲突!

     两个Pod互相不知道对方也在等同一个用户。
     防抖分散在各Pod里，谁也防不住谁。
```

**核心挑战：分布式环境下，同一用户的消息落到不同 Pod 后，如何保证 30s 防抖窗口内只提取一次记忆？**

## 9.2 提取相关存储分层

本章只涉及记忆**提取**的存储分层（调度队列、上下文暂存）。记忆**数据**本身存储在 PostgreSQL `agent_memories` 表（含 pgvector 向量字段），详见 design/08-database-schema.md 8.3.5。

| 层 | 介质 | 说明 |
|---|---|---|
| **记忆数据** | PostgreSQL `agent_memories` 表（含 pgvector） | 持久化，不可丢失。context 字段全量读取，facts 通过向量检索 |
| **提取队列** | Redis Sorted Set | 临时调度，丢了下次重新入队 |
| **对话上下文** | Redis String（TTL 300s） | 临时存消息 JSON，等提取 goroutine 来取 |

## 9.3 方案对比

| 方案 | 防抖效果 | 复杂度 | 额外组件 | 丢数据影响 |
|---|---|---|---|---|
| 各 Pod 本地 Timer | ❌ 各防各的 | 零 | 无 | — |
| 数据库轮询 + 去重表 | ⚠️ 需要额外表 | 中 | 无 | — |
| Redis LIST + 独立去重 | ⚠️ 需要两套操作 | 中 | Redis | 丢队列 |
| **Redis Sorted Set + ZRANGEBYSCORE + ZREM** | **✅** | **低** | Redis | 丢队列，下次入队恢复 |

**选择 Sorted Set** 的理由：

1. **member 唯一**：`ZADD` 同一 member 只更新 score，天然去重——同一用户多次入队自动合并
2. **score 做防抖窗口**：`score = now + debounce`，只取到期的，没到期的不处理
3. **ZREM 原子认领**：返回 1 = 抢到了，返回 0 = 别人抢了——不需要额外的锁
4. **对齐 StreamBridge**：pheromoneai 已经引入 Redis，不增加新组件

## 9.4 Redis 数据结构设计

```
Redis Key 布局:
═══════════════════════════════════════════════════════════════

1. 防抖调度队列 (Sorted Set)
   ┌─────────────────────────────────────────────────────────┐
   │ Key:     memory:queue                                   │
   │ 类型:    Sorted Set                                     │
   │ Member:  "{user_id}:{agent_name}"                        │
   │ Score:   Unix 时间戳 (秒) — 下次最早可处理时间            │
   │                                                        │
   │ 写入:    ZADD memory:queue {now + debounce} "u1:lead"   │
   │          (member 已存在 → 只更新 score，不新增)          │
   │                                                        │
   │ 读取:    ZRANGEBYSCORE memory:queue 0 {now} LIMIT 0 5  │
   │          (只取到期的，不破坏数据)                         │
   │                                                        │
   │ 认领:    ZREM memory:queue "u1:lead"                    │
   │          返回 1 → 抢到了                                 │
   │          返回 0 → 其他 Pod 抢先了                        │
   │                                                        │
   │ 作用:   分布式防抖 + 任务调度，一条 Sorted Set 全搞定     │
   └─────────────────────────────────────────────────────────┘

2. 对话上下文暂存 (String, TTL)
   ┌─────────────────────────────────────────────────────────┐
   │ Key:     memory:ctx:{user_id}:{agent_name}:{thread_id}   │
   │ 类型:    String (JSON)                                   │
   │ TTL:     300s (context_ttl，需 > debounce_seconds)       │
   │                                                        │
   │ 写入:    SET memory:ctx:u1:lead:thread_42 '{...}' EX 300│
   │ 读取:    GET memory:ctx:u1:lead:thread_42               │
   │ 删除:    DEL (处理完后立即清理)                           │
   │                                                        │
   │ 作用:   暂存对话消息，等提取线程来取。TTL 过期自动清理    │
   │ 注意:   Redis 重启后丢失，对应 queue 中的 member 因      │
   │         找不到上下文而被跳过，下次对话重新入队            │
   └─────────────────────────────────────────────────────────┘
```

**为什么不用 SET NX 锁？**

ZREM 返回 1 的那一刻，队列里已经没这条 member 了——不会有第二个 Pod 拿到。ZREM **本身就是原子认领操作**。

## 9.5 完整流程

### 9.5.1 入队（MemoryMiddleware 触发）

```
MemoryMiddleware.after_agent()
  │
  ├─ 1. 序列化对话上下文
  │     ctx_json = json.dumps({
  │         "thread_id": thread_id,
  │         "messages": messages_to_dict(messages),
  │         "agent_name": agent_name,
  │         "user_id": user_id,
  │         "correction_detected": correction,
  │         "reinforcement_detected": reinforcement,
  │     })
  │
  ├─ 2. 存入上下文
  │     SET memory:ctx:{user_id}:{agent_name}:{thread_id} ctx_json EX 300
  │
  └─ 3. 加入调度队列（防抖窗口 = now + 30s）
        ZADD memory:queue {now + 30s} "{user_id}:{agent_name}"

        member 已存在 → score 被更新为新的 {now + 30s} → 防抖窗口重置 ✅
        member 不存在 → 新增，等待到期
```

### 9.5.2 轮询提取（后台 goroutine）

每个 Worker Pod 启动一个 goroutine，定期执行以下逻辑：

1. `ZRANGEBYSCORE memory:queue 0 {now} LIMIT 0 5` — 读取到期的 member（不破坏数据）
2. 对每个 member（格式：`{uid}:{agent_id}`）：
   - `ZREM memory:queue {member}` — 原子认领，返回 1 表示抢到，返回 0 表示其他 Pod 已抢
   - `GET memory:ctx:{uid}:{agent_id}:{thread_id}` — 取上下文（可能已 TTL 过期，则跳过）
   - 调 LLM 提取记忆 → `UPSERT agent_memories`（context 字段 + facts）
   - `DEL memory:ctx:...` — 清理上下文
3. 随机间隔 20~40s 后再次轮询，避免多 Pod 同频

### 9.5.3 时序示例

```
时间线:
════════════════════════════════════════════════════════════════

  0s  用户发消息 → Pod A
      ├─ SET memory:ctx:u1:lead:th_1 EX 300
      └─ ZADD memory:queue 30 "u1:lead"
         队列: {"u1:lead": 30}

  5s  用户又发消息 → Pod B
      ├─ SET memory:ctx:u1:lead:th_1 EX 300  (覆盖，TTL 刷新)
      └─ ZADD memory:queue 35 "u1:lead"
         队列: {"u1:lead": 35}  ← score 被推到 35s，防抖窗口重置 ✅

 15s  用户再发消息 → Pod C
      ├─ SET memory:ctx:u1:lead:th_1 EX 300  (再次覆盖)
      └─ ZADD memory:queue 45 "u1:lead"
         队列: {"u1:lead": 45}  ← 又被推到 45s

  ─── 沉默 ───

 28s  Pod A 轮询: ZRANGEBYSCORE 0 28 → 空（u1:lead score=45 > 28)
 34s  Pod B 轮询: ZRANGEBYSCORE 0 34 → 空（u1:lead score=45 > 34)
 42s  Pod A 轮询: ZRANGEBYSCORE 0 42 → 空
 46s  Pod C 轮询: ZRANGEBYSCORE 0 46 → ["u1:lead"]  ← 到期!
      ├─ ZREM "u1:lead" → 1 ✅ (我拿到的)
      ├─ GET memory:ctx:u1:lead:th_1 → OK
      ├─ 调 LLM 提取记忆 → 写入 PV
      └─ DEL memory:ctx:u1:lead:th_1

 46s  Pod B 也醒来: ZRANGEBYSCORE 0 46 → ["u1:lead"]  (还在? 不，已被C ZREM)
      等一下... ZRANGEBYSCORE 和 ZREM 之间有时间差...
      
      但 ZREM 是原子的：Pod C 先执行 ZREM → 返回1，Pod B 后执行 ZREM → 返回0
      Pod B 拿到 0，跳过 ✅
      
      极端情况（同一毫秒）: 两个 Pod 都 ZRANGEBYSCORE 到了 "u1:lead"
      但 ZREM 是原子的，只有一个返回 1 ✅


结果: 3条消息 → 1次提取，防抖成功
```

## 9.6 防抖保护层级

| 层 | 操作 | 防什么 |
|---|---|---|
| **① member 唯一** | `ZADD` 同一 member 只更新 score | 同一用户多次入队自动合并 |
| **② score 窗口** | `ZRANGEBYSCORE 0 {now}` 只取到期 | 未到防抖窗口的不处理 |
| **③ ZREM 原子认领** | 返回 1 才往下走 | 多条 Pod 抢同一 member |
| **④ 上下文 TTL** | 300s 过期自动清理 | Redis 内存泄漏 |

## 9.7 降级与异常

### 9.7.1 Redis 不可达

```
异常路径:

入队时:
  ZADD 失败 → 降级为本地处理（直接在当前 Pod 的 Timer 中处理）
  回到本地模式：本地防抖，可能重复提取，但不会丢记忆

轮询时:
  ZRANGEBYSCORE 失败 → sleep 后重试
  连续失败超过阈值 → 降级为本地队列模式
```

### 9.7.2 上下文丢失

```
场景: Redis 在 ZADD 和 ZRANGEBYSCORE 之间重启
      → 上下文 key 丢失，但 queue member 还在

轮询线程:
  ZREM member → 1
  GET ctx → None  ← 上下文丢了
  → 跳过，不处理

下次用户发消息:
  ZADD 重新入队 + SET 重新存上下文
  → 自动恢复 ✅
```

### 9.7.3 提取失败

```
LLM 调用超时 / JSON 解析失败 / 文件写入失败:
  → 跳过，不重试
  → 不把 member 放回队列（避免死循环）
  → 下次用户发消息时重新入队
```

### 9.7.4 PV 挂载点短暂断开

```
PV 断开时: load / save 失败 → 跳过，本次提取丢失
PV 恢复后: 下次对话正常提取

结果: 丢一次提取机会，下次恢复 ✅
```

## 9.8 配置

```yaml
# config.yaml — memory 段新增字段

memory:
  # ── 现有字段 ──
  enabled: true
  debounce_seconds: 30          # 防抖窗口（秒），决定 Sorted Set 的 score 偏移
  storage_path: ""              # PV 挂载路径（空 = 默认 per-user 路径）
  model_name: null
  max_facts: 100
  injection_enabled: true
  max_injection_tokens: 2000

  # ── 集群模式新增 ──
  redis_url: ""                 # Redis URL，空 = 使用本地队列（本地模式兼容）
                                # 生产: "redis://redis-service:6379/0"
  poll_interval_base: 30.0      # 轮询基础间隔（秒）
  poll_interval_jitter: 10.0    # 随机抖动幅度（秒），实际间隔 = base ± random(jitter)
  context_ttl: 300              # 上下文的 Redis TTL（秒），需 > debounce_seconds

  # ── Phase 2 检索（pgvector 上线后启用）──
  retrieval:
    backend: "full"             # "full" = 全量注入（当前），"vector" = pgvector 语义检索
    top_k: 10                   # 检索返回的最大事实数
    embedding_model: "text-embedding-3-small"  # OpenAI embedding 模型
    embedding_dimensions: 1536  # 向量维度
    reranker:
      enabled: false            # 当前不需要重排序，见 9.13.2
```

## 9.9 内存估算

```
Sorted Set memory:queue
  每个 member: ~50 bytes（user_id + agent_name + score 开销）
  1000 并发用户: ~50KB

String memory:ctx:*
  每个上下文: ~5KB（消息 JSON）
  100 个待处理: ~500KB
  TTL 300s 自动清理

总计: < 1MB Redis 内存
```

## 9.10 降级策略

| 组件 | 正常模式 | Redis 不可达时 |
|---|---|---|
| 记忆存储 | PostgreSQL `agent_memories` 表（pgvector） | 不受影响（存储不依赖 Redis） |
| 提取队列 | Redis Sorted Set | 降级为当前 Pod 本地队列（进程内），无跨 Pod 防抖；下次 Redis 恢复后自动切回 |
| 提取 goroutine | 后台 goroutine，多 Pod 随机间隔 | 继续运行，但防抖效果下降（各 Pod 独立） |
| 去重 | ZADD member 唯一 + ZREM 原子认领 | 降级后可能重复提取，但 `UNIQUE (uid, agent_id, memory_type, content_md5)` 约束防止重复写入 |
| 检索 | Context 全量注入 + Facts pgvector top-10 | 不受影响 |

## 9.11 与 StreamBridge 的 Redis 共享

`RedisStreamBridge`（04-redis-streambridge.md）和本方案可以**共用同一个 Redis 实例**：

```
StreamBridge keys:    run:{rid}:stream / notify / status / cancel
Memory keys:          memory:queue / ctx:{uid}:{agent}:{tid}

Key 前缀隔离，互不冲突。
```

## 9.12 画像 vs 事实：两种数据，两种策略

pheromoneai v0.1 **直接使用 PostgreSQL `agent_memories` 表 + pgvector**，不经过文件存储阶段。

| | 用户画像 (profile) | 离散事实 (facts) |
|---|---|---|
| **是什么** | LLM 压缩后的**连贯叙事** | 独立的结构化**碎片** |
| **大小** | ~500 字（6 个 summary 字段） | 每条 ~50 字，可能 200+ 条 |
| **相关性** | **始终相关**，每次都要用 | **部分相关**，只有跟本轮话题有关的才需要 |
| **读取方式** | 全量读，整体注入 | 按需检索，只取 top-K |
| **更新方式** | LLM 整体重写摘要（低频） | 逐条增删改（高频） |
| **一致性要求** | 高，必须是完整叙事 | 低，每条独立 |
| **存储方式** | `agent_memories`（`memory_type != 'fact'`，content_md5='context'） | `agent_memories`（`memory_type = 'fact'`，含 pgvector embedding） |

**画像不能进向量库。** 如果把 "用户是SEO运营，负责官网内容，偏好正式语气，最近在推新产品线" 拆成 4 个向量 chunk，检索时可能只召回其中 2 个，LLM 拿到的用户画像就是碎片化的——"偏好正式语气 + 最近在推新产品线"，但丢了"SEO运营"的身份上下文。

## 9.13 检索策略与重排序

### 9.13.1 检索时机：session 开始 1 次，不是每轮

```
方案 A（每轮检索）:
  Turn 1: 用户问"改写文章" → 检索 → top-5 相关事实 → 注入
  Turn 2: 用户说"翻译一下" → 检索 → top-5 不同的事实 → 注入
  Turn 3: 用户说"回到刚才的文章" → 检索 → 事实又变了
  ❌ LLM 困惑：每轮看到的记忆不一样

方案 B（session 开始 1 次）:
  Session 开始: 用户第一条消息 → 检索 → top-10 → 冻结快照
  整个 session: 不再检索，记忆不变
  ✅ LLM 稳定：整个对话中看到的记忆一致
```

**选择方案 B。** 这与当前 eino 的冻结快照模式一致，只是把"全量 100 条"换成了"检索 top-10"。画像部分始终全量注入，不受检索影响。

### 9.13.2 为什么不需要重排序

重排序（reranking）在标准 RAG 管道中是**粗排 → 精排**的第二阶段：

```
粗排: embedding 相似度 → top-50
精排: cross-encoder 重排序 → top-10
```

**pheromoneai 的事实检索不需要重排序，三个条件都不满足：**

**条件一：候选池太小。** 典型 RAG 从百万文档中召回 50 份再精排。pheromoneai 的用户事实池只有 50-200 条，直接取 top-10，embedding 已经够准。重排序要解决的问题（"50 份里混了很多噪音"）根本不存在。

**条件二：事实短且含义独立。** 典型 RAG 面对的是长文档："React 18 并发特性如何影响 SSR？"——5 篇 5000 字文档，讨论不同方面，需要 cross-encoder 理解哪个真正回答了问题。pheromoneai 的事实是 "用户喜欢标题带数字" vs "用户偏好正式语气" vs "用户是 SEO 运营"——每条 5-30 字，含义截然不同，embedding 直接能区分。

**条件三：容错成本低。** 重排序需要额外调用 cross-encoder（BGE-reranker-v2 或 Cohere Rerank API），每次 50-200ms + 模型成本。但 pheromoneai 的场景中：多召回一条无关事实 → LLM 自己忽略，影响极低；少召回一条相关事实 → 只是缺了一条偏好提示，LLM 仍然能完成任务。花额外延迟和成本去优化"可能少一条事实"的边际情况，不值。

**什么时候需要加重排序：** 三个条件满足任意一个时再考虑——
- 事实池 > 1000 条
- 事实内容高度相似（都在说同一类事情）
- 生产观察到："相关事实经常排在检索结果的第 11-20 位"

**当前结论：不需要。pgvector 的 `embedding <=> $query_embedding` 直接取 top-10 就够。**

## 9.14 实施清单

| 任务 | 工作量 |
|---|---|
| `MemoryConfig` 加 `redis_url`、`poll_interval_*`、`context_ttl` 配置项 | 0.5h |
| 内存提取队列改为 Redis Sorted Set 实现（ZADD 入队 + goroutine 轮询） | 2h |
| `go.mod` 加 Redis 客户端依赖（如 `github.com/redis/go-redis/v9`） | 0.1h |
| 单元测试 | 1h |
| 集成测试（多 Worker 并发 + Redis 故障模拟） | 1h |

**总计：~5h**
