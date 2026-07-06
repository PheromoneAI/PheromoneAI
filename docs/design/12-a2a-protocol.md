# D12. A2A 通信协议

> 版本：v0.1.0-draft  
> 日期：2026-06-22  
> 状态：设计阶段

## 12.1 定位

pheromoneai 作为 **多 Agent 协作平台**，平台上的 Agent 不是孤立运行的。它们需要：

1. **发现彼此** — Agent "内容工坊" 怎么知道 Agent "翻译官" 存在？
2. **互相调用** — Agent "内容工坊" 怎么把翻译任务发给 Agent "翻译官"？
3. **接收结果** — 结果怎么回传？同步还是异步？
4. **管理会话** — 多次调用是共享上下文还是独立执行？

### 12.1.1 参考设计

| 来源 | 模式 | pheromoneai 借鉴 |
|------|------|---------|
| **eino task tool** | Lead Agent → task(subagent_type=...) → ToolMessage | Agent 间调用的工具化接口 |
| **DeepAgents SubAgentMiddleware** | Agent → task(subagent_type=...) → 同步 invoke / 异步 start+check | 同步阻塞 & 异步非阻塞双模式 |
| **DeepAgents AsyncSubAgentMiddleware** | Agent → start_async_task → task_id → check_async_task → result | 异步任务的完整生命周期管理 |
| **crewAI Delegation** | Agent A → AskAgentB / DelegateToAgentB tool → result | Agent 间对话式委托、多轮追问 |
| **crewAI A2A Client/Server** | A2AClientConfig / A2AServerConfig + JSON-RPC/gRPC | A2A 协议的完整实现、Agent Card 自动生成 |
| **Google A2A Protocol** | Agent Card + tasks/send/get/cancel + SSE streaming | 行业标准协议语义 |
| **eino Checkpoint** | thread_id 隔离的增量状态快照 | A2A Session 的状态持久化 |

---

## 12.2 核心概念

### 12.2.1 Agent、Thread、Run 的层次关系

```
Agent (身份)
  │
  ├─ Thread (会话 / 记忆边界)
  │   │
  │   ├─ Run (单次任务执行)
  │   ├─ Run
  │   └─ Run
  │
  ├─ Thread (另一个会话)
  │   │
  │   └─ Run
  │
  ...
```

| 概念 | pheromoneai 设计 | A2A 扩展 | 说明 |
|------|---------------|----------|------|
| **Agent** | `assistant_id` | `assistant_id` | 平台上的独立 Agent 实体 |
| **Thread** | `thread_id` (用户会话) | `session_id` (A2A 会话) | 记忆边界，同 thread 内共享 checkpoint |
| **Run** | `run_id` (单次执行) | `run_id` (单次调用) | 一次 A2A 调用 = 一个 run |

### 12.2.2 Thread 在 A2A 中的角色

```
用户和 Agent A 的会话:                     Agent A 和 Agent B 的 A2A 会话:

thread-001  (用户C ↔ 内容工坊)              a2a-session-trans-001  (内容工坊 ↔ 翻译官)
  ├─ run-001: "翻译+审核"                      ├─ run-A: "翻译产品介绍"
  │   Agent思考                               │   checkpoint: 任务描述 + 输出
  │   ├─ a2a_call(翻译官) ──────────►          │
  │   ├─ a2a_call(审核官) ──────────►          ├─ run-B: "改成正式语气"  
  │   └─ 汇总返回                              │   从 checkpoint 加载 run-A
  │                                            │   翻译官知道上次翻译了什么
  ├─ run-002: "翻译改成正式语气"
  │   a2a_call(翻译官, session="trans-001")─►  ← 同一个 session!
  │
  └─ run-003: "翻译另一篇文档"
      a2a_call(翻译官, session=None) ────►  a2a-session-trans-002  (全新 session)
```

**核心原则**：

- Agent A 和 Agent B 之间的 A2A 会话是**独立的 thread**，和 Agent A 与用户之间的 thread 分开
- 同一个 A2A session 内的多次调用**共享 checkpoint**，Agent B 能记住之前的交互
- A2A session 的生命周期由**调用方 Agent** 决定：同一个任务复用，新任务新建

---

## 12.3 Agent 发现 (Discovery)

### 12.3.1 Agent Card

每个 `published` 状态的 Agent 自动生成 Agent Card：

```json
// GET /agents/{agent_id}/.well-known/agent-card.json

{
  "name": "翻译官",
  "description": "多语种翻译Agent，支持中英日韩法德，适合产品文档、营销文案等场景",
  "url": "https://platform.example.com/agents/agent-translator",
  "provider": {
    "name": "pheromoneai",
    "url": "https://platform.example.com"
  },
  "visibility": "public",
  "team_id": "team-marketing",
  "capabilities": {
    "streaming": true,
    "pushNotifications": false
  },
  "skills": [
    {
      "name": "translation",
      "description": "文本翻译服务",
      "inputModes": ["text"],
      "outputModes": ["text"]
    }
  ],
  "defaultInputModes": ["text"],
  "defaultOutputModes": ["text"],
  "securitySchemes": {
    "bearer": { "scheme": "bearer" },
    "aksk": { "scheme": "aksk" }
  },
  "protocolVersion": "0.3.0"
}
```

### 12.3.2 可见性与发现范围

Agent 的 `visibility` 决定谁可以通过 `discover_agents` 发现它：

| visibility | A2A 发现范围 |
|------------|-------------|
| `private` | 仅同 Team 的 Agent 可发现 |
| `public` | 平台内所有 Team 的 Agent 可发现 |

- 新建 Agent 默认 `private`
- 改为 `public` 后，其他 Team 的 Agent 可以 `discover_agents` 到它，并 `a2a_call` 调用它
- 不存在跨组织访问（当前多租户场景）

### 12.3.3 discover_agents 工具

Agent 通过 `discover_agents` 工具动态发现其他 Agent：

```go
# Agent 看到的工具签名
discover_agents(
    skill: str | None = None,         # 按技能过滤，如 "translation"
    input_mode: str | None = None,    # 按输入类型过滤，如 "text"
    output_mode: str | None = None,   # 按输出类型过滤，如 "text"
    keyword: str | None = None,       # 按名称/描述关键词搜索
) -> list[AgentCard]
```

**实现**：

```sql
-- discover_agents 内部查询
-- $caller_team_id = 调用方 Agent 所属的 team_id

SELECT agent_id, name, description, agent_card
FROM agents
WHERE status = 'published'
  AND agent_id != $caller_agent_id   -- 排除自己
  AND deleted_at IS NULL
  AND (
    -- 同 Team 可见所有（含 private）
    team_id = $caller_team_id
    OR
    -- 跨 Team 仅可见 public
    visibility = 'public'
  )
  AND ($skill IS NULL 
       OR agent_card->'skills' @> jsonb_build_array(jsonb_build_object('name', $skill)))
  -- 脱敏返回：不返回 AK/SK、api_tokens、secret_key_encrypted
```

### 12.3.4 完整发现流程

```
Agent "内容工坊"(来自 Team: 内容组) 收到用户消息: "翻译并审核这篇产品介绍"

  1. Agent 思考: "我需要翻译和审核能力。但我自己没有这些工具。"
     
  2. Agent 调用: discover_agents(skill="translation")
     → 搜索范围: 
       - 内容组内的所有 published Agent (含 private)
       - 其他 Team 标记为 public 的 Agent
     → [{name: "翻译官", visibility: "public", team: "内容组", skills: [...]}]
     
  3. Agent 调用: discover_agents(skill="audit")
     → [{name: "合规审核", visibility: "public", team: "法务组", skills: [...]}]
     
  4. Agent 决定使用 "翻译官" 和 "合规审核"
     → 并行调用 a2a_call()
```

---

## 12.4 A2A 调用模式

### 12.4.1 工具签名

```go
a2a_call(
    # ── 必填 ──
    agent_id: str,              # 目标 Agent ID，如 "agent-translator"
    message: A2AMessage,        # A2A Message 格式
    
    # ── 会话管理 ──
    session_id: str | None = None,  # A2A session ID
                                    # None = 新 session (每次独立)
                                    # 指定 = 复用已有 session (共享 checkpoint)
    
    # ── 执行模式 ──
    wait: bool = True,              # True = 同步等待结果
                                    # False = 异步，立即返回 task_id
    
    # ── 超时控制 ──
    timeout_seconds: int = 300,     # 仅在 wait=True 时生效
    
    # ── 回调 ──
    webhook_url: str | None = None, # 仅在 wait=False 时可用
                                    # 任务完成后 POST 结果到此 URL
)
```

### 12.4.2 A2A Message 格式

遵循 Google A2A 规范的多模态消息：

```json
{
  "role": "user",
  "parts": [
    {
      "type": "text",
      "text": "请将以下中文产品介绍翻译为英文，保持专业语气。"
    },
    {
      "type": "text",
      "text": "原文本:\n\n我们的最新智能手表采用了..."
    }
  ]
}
```

**调用方 Agent 决定传多少上下文**：

```go
# 方式1: 只传任务本身
a2a_call(agent_id="translator", message={
    "role": "user",
    "parts": [{"type": "text", "text": "翻译: [原文本]"}]
})

# 方式2: 附带工作上下文（最常用）
a2a_call(agent_id="translator", message={
    "role": "user",
    "parts": [
        {"type": "text", "text": "背景: 这是面向海外消费者的产品介绍"},
        {"type": "text", "text": "风格: 专业但亲和"},
        {"type": "text", "text": "任务: 翻译以下内容\n\n[原文本]"}
    ]
})

# 方式3: 完整历史传递 (极少用，仅在转接场景)
a2a_call(agent_id="support-human", message={
    "role": "user",
    "parts": [
        {"type": "text", "text": "用户历史:\n[完整对话记录]"},
        {"type": "text", "text": "当前问题:\n[用户最后一条消息]"}
    ]
})
```

---

## 12.5 同步调用 (wait=true)

### 12.5.1 流程

```
═══════════════════════════════════════════════════════════════
同步 A2A 调用：Agent A 等待 Agent B 完成后继续
═══════════════════════════════════════════════════════════════

Agent A Worker                          Gateway + DB
────────────                           ────────────
  │
  ├─ a2a_call(agent_id="translator",
  │           message=...,
  │           session_id="trans-001",
  │           wait=true)
  │
  │  工具内部:
  │    POST /a2a/tasks/send ────────►  Gateway
  │                                        ├─ 认证: 验 Agent A 的 service token
  │                                        ├─ 鉴权: Agent A 有权调 Agent B 吗?
  │                                        ├─ INSERT runs (
  │                                        │     run_id="run-trans-001",
  │                                        │     thread_id="a2a-session-trans-001",
  │                                        │     assistant_id="agent-translator",
  │                                        │     status="pending",
  │                                        │     kwargs_json='{"input": "翻译:..."}',
  │                                        │     metadata={
  │                                        │       "a2a_task": true,
  │                                        │       "caller_agent_id": "agent-rewriter",
  │                                        │       "caller_run_id": "run-rewriter-001"
  │                                        │     }
  │                                        │   )
  │                                    ←   返回 {"task_id": "run-trans-001"}
  │                           │
  │   轮询等待:               │
  │   loop:                   │
  │     GET /a2a/tasks/get    │       Worker 抢到 run-trans-001
  │     ?task_id=...     ────►         ├─ make_lead_agent("agent-translator")
  │                                    ├─ 从 checkpoint 加载 session 上下文
  │                                    ├─ agent.astream()
  │                                    └─ UPDATE runs SET status="success"
  │     ← {"status":"running"}  │
  │     ← {"status":"success",  │
  │         "result":"Product.."}│
  │
  ├─ 拿到 result → 继续思考
  │   "翻译完成了，文本是 Product Introduction..."
  │   "接下来调审核官"
  │
  └─ 继续下一步
```

### 12.5.2 等待实现

`a2a_call` 工具内部的同步等待有两种可选实现：

**方式 1：轮询（简单，适合短任务）**
- 每 1s 查一次 `runs` 表的 `status` 字段
- status 进入终态（`success / error / cancelled / timeout`）则返回
- 超时 → 调 cancel API，抛 `A2ATimeoutError`

**方式 2：Redis 订阅（高效，适合需快速响应的场景）**
- 先查一次 `runs` 表，如果已完成则直接返回
- 否则订阅 Redis Pub/Sub `run:{runID}:status` channel
- 收到 success 信号后再查 `runs` 表拿完整结果
- 超时 → 取消订阅，抛 `A2ATimeoutError`

### 12.5.3 适用场景

- 翻译、摘要、改写：Agent A 必须拿到结果才能继续
- 并行独立任务：翻译 + 审核 同时发起，都 wait=true
- 任务时长 < 60s 的短任务

---

## 12.6 异步调用 (wait=false)

### 12.6.1 流程

```
═══════════════════════════════════════════════════════════════
异步 A2A 调用：Agent A 继续工作，Agent B 完成后回调通知
═══════════════════════════════════════════════════════════════

Agent A Worker                          Gateway + DB
────────────                           ────────────
  │
  ├─ a2a_call(agent_id="auditor",
  │           message=...,
  │           session_id="audit-001",
  │           wait=false,
  │           webhook_url="platform://agents/agent-rewriter/webhook")
  │
  │  工具内部:
  │    POST /a2a/tasks/send ────────►  Gateway
  │                                        └─ INSERT runs (status="pending")
  │                                    ←  {"task_id": "run-audit-001",
  │                                        "status": "pending"}
  │
  ├─ 立即返回: "审核已提交，task_id=run-audit-001"
  │
  ├─ Agent 告诉用户:
  │   "翻译已完成，审核已提交后台处理中。
  │    审核完成后我会自动通知您。"
  │
  ├─ Agent 继续处理其他事情 (或者结束当前 run)
  │
  │
  │   ... Agent B 执行中 ... (可能几分钟)
  │
  │                          │
  │   Worker 执行 run-audit-001
  │   ├─ make_lead_agent("agent-auditor")
  │   ├─ agent.astream()
  │   └─ UPDATE runs SET
  │       status="success",
  │       last_ai_message='{"passed":true,"issues":[]}'
  │                          │
  │                          ├─ Redis PUBLISH run:run-audit-001:status "success"
  │                          │
  │   Redis PUBLISH           │
  │   run:run-rewriter-001:   │
  │   external_event ◄────────┘
  │
  ├─ Agent A Worker 收到 external_event:
  │   <external_event type="a2a_result">
  │     task_id: run-audit-001
  │     agent: agent-auditor
  │     result: {"passed": true, "issues": [], "score": 98}
  │   </external_event>
  │
  ├─ Agent A 继续:
  │   "审核结果回来了: 通过，评分98/100"
  │   "汇总: 翻译完成 + 审核通过，可以发布了"
  │
  └─ 推送给用户
```

### 12.6.2 异步回调的实现

复用 已有的 `external_event` 机制（来自 11-async-callback-and-cancel.md）：

```
Agent B run 完成
    │
    ├─ 1. UPDATE runs SET status = 'success'
    │
    └─ 2. 检查 runs.metadata.caller_run_id
          如果存在（说明是 A2A 调用）
          │
          ├─ 3. Redis PUBLISH run:{caller_run_id}:external_event
          │      消息体: {
          │        "type": "a2a_result",
          │        "task_id": "run-audit-001",
          │        "agent_id": "agent-auditor",
          │        "result": "...",
          │        "session_id": "a2a-session-audit-001"
          │      }
          │
          └─ 4. 调用方 Worker 收到 → 注入 <external_event> system message
                 → Agent A 在下一轮对话中看到这个事件
```

### 12.6.3 适用场景

- 审核、长文档处理：执行时间 > 60s
- Agent A 不需要立即拿到结果
- Agent A 还有其他任务可以并行处理
- 用户期望"后台处理，完成后通知"

---

## 12.7 会话管理 (A2A Session)

### 12.7.1 Session 的生命周期

```
A2A Session = Agent A 和 Agent B 之间的一组关联调用

生命周期由调用方 Agent 控制:

  新建: a2a_call(session_id=None) 或 a2a_call(session_id="new-id")
  复用: a2a_call(session_id="existing-id") 
  废弃: 不再使用，由 GC 清理 (保留 N 天后清理 checkpoint)
```

### 12.7.2 何时复用 Session

```
同一个任务的多轮迭代 → 复用 session
─────────────────────────────────────

a2a_call(translator, "翻译产品介绍", session="trans-001")    ← 新建
  → "Product Introduction: Our latest..."
  
a2a_call(translator, "语气改成更正式的", session="trans-001")  ← 复用
  → 翻译官从 checkpoint 加载上次的翻译结果
  → 基于现有译文调整，而不是重新翻译
  → 省 token + 一致性更好
  
a2a_call(translator, "industry 这个词改成 sector", session="trans-001")  ← 复用
  → 翻译官知道上下文，精准修改


不同任务 → 新建 session
──────────────────────

a2a_call(translator, "翻译产品介绍", session="trans-001")     ← 产品介绍
a2a_call(translator, "翻译技术文档", session=None)            ← 全新 session
  → 不加载之前的翻译上下文
  → 技术文档和产品介绍是完全不同的任务
```

### 12.7.3 Session 在 System Prompt 中的提示

```markdown
## A2A Session 管理

当你调用其他 Agent 时:
- 同一个任务需要多轮迭代 → **复用同一个 session_id**
  例: 翻译→改语气→改术语 = 同一个 session
- 完全不同的任务 → **使用新的 session_id 或不传**
  例: 翻译产品介绍 结束后，翻译技术文档 = 新 session

Session 复用意味着对方 Agent 能从之前的交互中获取上下文，
减少重复信息传递。Session 里的对话历史越多，对方越能理解你的需求。
```

### 12.7.4 Session 的 Checkpoint 管理

```
eino Checkpoint 自动处理状态持久化:

a2a-session-trans-001 (thread_id)
  │
  ├─ run-A: checkpoint_1 (建立翻译任务上下文)
  │   state.messages = [
  │     HumanMessage("翻译产品介绍..."),
  │     AIMessage("Product Introduction: ...")
  │   ]
  │
  ├─ run-B: checkpoint_2 (从 checkpoint_1 恢复，追加)
  │   state.messages = [
  │     HumanMessage("翻译产品介绍..."),
  │     AIMessage("Product Introduction: ..."),
  │     HumanMessage("改成正式语气"),
  │     AIMessage("Product Introduction (formal): ...")
  │   ]
  │
  │   翻译官看到了完整的交互历史
  │   → 知道原始翻译是什么 → 知道要改什么
  │
  └─ run-C: checkpoint_3 (继续追加)
      state.messages = [...全部历史...]
      → 翻译官知道原始翻译 + 上次改动 + 这次的更改请求
```

### 12.7.5 Session 清理

每天凌晨由 CronJob 执行清理逻辑（`internal/worker/session_gc.go`）：

1. 查询超过 30 天未使用的 A2A session：
   ```sql
   SELECT DISTINCT thread_id FROM runs
   WHERE metadata->>'a2a_task' = 'true'
     AND thread_id LIKE 'a2a-session-%'
     AND updated_at < now() - interval '30 days'
   ```
2. 对每个 `thread_id`，调用 `CheckPointStore.Delete(ctx, threadID)` 删除 checkpoint（需 CheckPointStore 实现 `core.CheckPointDeleter` 接口）
3. 记录清理日志

---

## 12.8 A2A 与 Subagent Task Tool 的定位

### 12.8.1 对比

| | `task` (Subagent) | `a2a_call` (A2A) |
|---|---|---|
| **调用对象** | 无状态通用执行器 | 有身份的独立 Agent |
| **记忆** | 无 (每次新建) | 有 (独立 memory.json + checkpoint) |
| **能力** | 继承主 Agent 的 tools | 自己配置的 tools/skills/MCP |
| **所有者** | 无 | 平台上有明确 owner |
| **生命周期** | Run 结束即销毁 | draft → published → disabled |
| **对外服务** | 不能 | 通过 AK/SK 或 Bearer 独立对外 |
| **发现方式** | 预配置 (config.yaml subagents) | 运行时 discovery (Agent Card) |
| **适用场景** | 并行拆分独立计算 | 调用专业 Agent 能力 |

### 12.8.2 共存策略

Agent 的工具列表同时包含以下三类工具：

- `task` — 已有：启动通用子代理（自己拆分并行执行）
- `a2a_call` — 新增：调用平台上的独立 Agent
- `discover_agents` — 新增：发现平台上的 Agent

**什么时候用 `task`**：

- Agent 需要同时搜索多个数据源 → `task` 并行
- Agent 需要独立验证某个计算结果 → `task` 隔离执行
- "我自己就能做的事，只是并行或隔离一下"

**什么时候用 `a2a_call`**：

- Agent 需要翻译能力，但自己没有 → `a2a_call(翻译官)`
- Agent 需要审核能力，但自己没有 → `a2a_call(审核官)`
- "这不是我的专业，需要找有对应 skills/tools 的 Agent"

---

## 12.9 runs 表 A2A 扩展

### 12.9.1 runs 表 A2A 扩展字段

`runs` 表新增以下字段（DDL 见 design/08-database-schema.md § 8.4.1）：

| 字段 | 类型 | 说明 |
|------|------|------|
| `caller_agent_id` | VARCHAR(64) | 哪个 Agent 发起的调用（null = 用户直接调用） |
| `caller_run_id` | VARCHAR(64) | 调用方的哪个 run 发起的（用于异步回调路由） |
| `a2a_session_id` | VARCHAR(64) | A2A session 标识（等同于 eino 的 thread_id） |
| `a2a_wait_mode` | BOOLEAN | true = 同步，false = 异步 |

`metadata_json` 中同时标记 `"a2a_task": true`，用于查询过滤。

### 12.9.2 查询：Agent 间调用关系

```sql
-- 查询 Agent "内容工坊" 调用了哪些 Agent
SELECT 
    caller_agent_id,
    assistant_id,
    COUNT(*) as call_count,
    SUM((metadata->>'total_tokens')::int) as total_tokens
FROM runs
WHERE caller_agent_id = 'agent-rewriter'
  AND created_at > now() - interval '7 days'
GROUP BY caller_agent_id, assistant_id;

-- 查询 Agent "翻译官" 被哪些 Agent 调用了
SELECT 
    caller_agent_id,
    COUNT(*) as call_count,
    AVG(EXTRACT(EPOCH FROM (updated_at - created_at))) as avg_duration_sec
FROM runs
WHERE assistant_id = 'agent-translator'
  AND caller_agent_id IS NOT NULL
  AND created_at > now() - interval '7 days'
GROUP BY caller_agent_id;
```

---

## 12.10 安全与鉴权

### 12.10.1 内部 Agent 间调用

每个 Agent 在平台内部有一个 service token（自动注入，Agent 开发者不需要关心）。

Gateway A2A 认证中间件验证流程：
1. 解析 `Authorization: Bearer <service_token>`，解码得 `caller_agent_id` 和 `caller_team_id`
2. 查 `agents` 表验证调用方 Agent 存在且 published
3. 查 `agents` 表验证目标 Agent 存在且 published
4. 检查可见性：`private` Agent 只能被同 Team Agent 调用，否则 403

### 12.10.2 外部调用平台 Agent

复用 12-agent-platform.md 中已有的 AK/SK 和 Bearer Token 认证：

```
外部系统
  │
  │ POST /a2a/tasks/send
  │ Authorization: HMAC-SHA256 签名 (AK/SK)
  │ 或
  │ Authorization: Bearer agt-xxxxxxxx
  │
  ▼
Gateway 认证 → 写入 runs 表
```

---

## 12.11 Gateway A2A 端点

### 12.11.1 端点列表

```
# Agent Card (发现)
GET  /agents/{agent_id}/.well-known/agent-card.json

# A2A Tasks
POST /a2a/tasks/send       # 创建任务
POST /a2a/tasks/get        # 查询任务
POST /a2a/tasks/cancel     # 取消任务

# A2A Registry (发现所有)
GET  /a2a/agents            # 列出所有 published Agent 的摘要
     ?skill=translation      # 按技能过滤
     ?keyword=翻译            # 按关键词搜索
```

### 12.11.2 端点行为约定

**POST `/a2a/tasks/send`**：
- 认证：内部用 service token，外部用 AK/SK 或 Bearer（同一端点，auth context 区分来源）
- 幂等写入 `runs` 表，`thread_id` = `request.session_id`（无则生成 `a2a-session-{uuid[:12]}`）
- `assistant_id` = 目标 Agent ID；`metadata_json` 包含 `a2a_task=true`、`caller_agent_id`、`session_id`、`wait_mode`
- 返回 `{task_id, status: "pending", session_id}`

**POST `/a2a/tasks/get`**：
- 返回 `{task_id, status, agent_id}`，status 为 success 时附带 `result`，error 时附带 `error`

**POST `/a2a/tasks/cancel`**：
- status 不在 pending/running → 409
- status 为 running → 通过 `XADD run:{runID}:cancel` 通知 Worker 取消
- 更新 `runs.status = 'cancelled'`

---

## 12.12 对比：pheromoneai A2A vs 业界方案

| 维度 | eino task tool | DeepAgents SubAgent | crewAI Delegation | pheromoneai A2A |
|------|-------------------|--------------------|--------------------|--------|
| **Agent 发现** | 预配置 subagents_config | 预配置 subagents 参数 | Crew 初始化时知悉 | Runtime discovery (Agent Card + SQL) |
| **Agent 身份** | 类型 (general-purpose/bash) | 类型 (name+description) | role+goal+backstory | 独立 Agent (SOUL+schema) |
| **跨 Agent 记忆** | 无 | 无 | Crew 级 Memory | 独立 memory + A2A session checkpoint |
| **同步模式** | ✅ 轮询等待 | ✅ invoke 阻塞 | ✅ execute_sync | ✅ wait=true (轮询+Redis) |
| **异步模式** | ❌ 无 | ✅ AsyncSubAgent (仅远程) | ✅ async_execution | ✅ wait=false (external_event) |
| **多轮会话** | ❌ 每次独立 | ❌ 每次独立 | ✅ Delegation 可追问 | ✅ session_id 复用 checkpoint |
| **结构化的上下文传递** | ❌ 裸文本 prompt | ❌ 裸文本 prompt | ✅ Task context + 模板注入 | ✅ A2A Message (多模态 parts) |
| **跨平台** | ❌ 进程内 | ✅ Agent Protocol (远程) | ✅ A2A JSON-RPC/gRPC | ✅ A2A Gateway (统一入口) |
| **认证** | 无 | x-auth-scheme | JWS/AK/OAuth | AK/SK + Bearer Token |
| **安全模型** | 无 | 无 | Guardrail + Fingerprint | 认证+鉴权 (内部/外部同一套) |

---

## 12.13 实施路线

### 阶段一 (v0.1 — 基础)

- [ ] `agents` 表新增 `agent_card` JSONB 字段
- [ ] Agent 发布时自动生成 Agent Card
- [ ] `discover_agents` 工具 (SQL 查询 + 脱敏返回)
- [ ] `a2a_call` 工具 (同步模式, wait=true)
- [ ] `runs` 表新增 `caller_agent_id` / `session_id` 字段
- [ ] A2A session checkpoint 自动管理

### 阶段二 (v0.2 — 异步)

- [ ] `a2a_call` 异步模式 (wait=false)
- [ ] 基于 external_event 的 A2A 结果回调
- [ ] 异步任务状态通知 (Redis Pub/Sub)
- [ ] A2A 超时和取消

### 阶段三 (v0.3 — 开放)

- [ ] Gateway A2A 端点 (/.well-known/agent-card.json, /a2a/tasks/*)
- [ ] 外部 AK/SK 认证对接 A2A 端点
- [ ] A2A 调用计量和计费
- [ ] A2A session GC

