# D11. Agent 管理

## 11.1 定位

pheromoneai 从"内部内容改写工具"升级为 **多 Agent 协作平台**。平台采用类 GitHub 的 **Team → Agent** 两层模型：

```
登录平台
  │
  ├─ 加入 / 创建 Team
  ├─ 在 Team 下创建 Agent → 配置人设 / Skills / Tools / MCP / 模型
  ├─ Web 沙盒测试 → 聊天调试，实时看思考/步骤/内容
  ├─ 发布 Agent → 生成 API 凭证（AK/SK + Bearer Token）
  ├─ 对接渠道 → 飞书 / 微信 / Kafka / REST API
  └─ 监控运行 → 调用量 / 错误 / 日志
```

**核心约束**：Agent 必须挂在 Team 下，不存在游离的个人 Agent。Agent 是组织的共享资产，不是个人工具。

> 产品形态细节见 [../requirements/02-product-model.md](../requirements/02-product-model.md)。

核心对标 Dify 的 "创建 → 测试 → 发布 → API/渠道" 工作流，但 Agent 本身基于 eino。

## 11.2 Agent 数据模型

`agents` 表字段定义见 [design/08-database-schema.md § 8.3.1](./08-database-schema.md)。以下列出关键字段语义：

| 字段 | 类型 | 说明 |
|------|------|------|
| `agent_id` | VARCHAR(64) PK | 平台内唯一标识 |
| `name` | VARCHAR(128) | Team 内唯一，用于 URL 路径 `/api/agents/{name}` |
| `soul` | TEXT | SOUL.md 全文（系统 Prompt） |
| `model_name` | VARCHAR(128) | 指向 `team_models.id`（外键值，非模型名字符串） |
| `tool_groups` | JSONB | `null`=全部，`[]`=无，`["web"]`=指定 |
| `skills` | JSONB | 关联 `agent_skills` 表（skill_id 列表） |
| `mcp_servers` | JSONB | 关联 `agent_mcp_servers` 表 |
| `status` | VARCHAR(16) | `draft` / `published` / `disabled` / `archived` |
| `team_id` | VARCHAR(64) FK | 所属 Team（必填） |
| `visibility` | VARCHAR(16) | `private`（仅同 Team A2A）/ `public`（全平台 A2A） |
| `created_by` | VARCHAR(64) | 审计字段，创建者 user_id，非所有权 |
| `owners[]` | — | 通过 `agent_members` 表实现（agents 表无此列） |

## 11.3 外部访问认证

两种方式，用户自选。

### 11.3.1 Bearer Token（简单模式）

```
Authorization: Bearer agt-xxxxxxxxxxxx
```

适用：前端、脚本、低安全需求的内部调用。

```go
class ApiToken(BaseModel):
    id: str                            # token_xxx
    name: str                          # "生产环境" / "测试脚本"
    token_prefix: str                  # agt-xxxx
    token_hash: str                    # SHA-256 哈希存储
    scopes: list[str] = ["runs:create", "runs:read"]
    created_at: datetime
    last_used_at: datetime | None
    expires_at: datetime | None        # null = 永不过期
```

每个 Agent 可创建多个 Token，分别吊销。

### 11.3.2 AK/SK（HMAC 签名，安全模式）

```
创建 Agent 时自动生成一对：
  access_key: "AK-3f2a1b8c"            (明文存储)
  secret_key: "SK-xxxxxxxx...xxxx"      (仅创建时展示一次，加密存储)

HMAC 调用方式:
  POST /api/v1/agents/{agent_id}/runs/stream
  X-Agent-Id: agent_3f2a1b8c
  X-Timestamp: 1781667293
  X-Nonce: random_uuid
  X-Signature: HMAC-SHA256(body + timestamp + nonce + sk)
```

适用：服务端对接、Kafka Consumer、高安全场景。SK 可手动重置——旧 SK 立即失效。

### 11.3.3 认证中间件

`/api/v1/*` 的外部 API 中间件按优先级尝试以下认证方式：

1. `Authorization: Bearer agt-xxx` → 查 `agent_api_tokens` 表，SHA-256 比对 `token_hash`
2. `X-Agent-Id` + `X-Signature`（HMAC-SHA256） → 查 `agents` 表获取 `access_key`，HMAC 验签
3. 都不匹配 → 401

外部 API 路由都在 `/api/v1/agents/{agent_id}/*` 下，与内部 `/api/*` 隔离。认证中间件只作用于 `/api/v1/*`。

## 11.4 渠道对接

### 11.4.1 独立应用模式

每个 Agent 自己配飞书/微信/Kafka 的凭证，完全独立。

```
Agent A（内容改写）    Agent B（客服）      Agent C（审核）
   │                     │                    │
   ├─ 飞书 app_1         ├─ 飞书 app_2        ├─ Kafka topic_a
   ├─ Kafka topic_b      └─ 微信 bot_1        └─ API (AK/SK)
   └─ API (Bearer)
```

### 11.4.2 数据模型

渠道配置存储在 `agent_channels` 表（JSONB），结构说明：

**飞书 (`channel_type = 'feishu'`)**：
- `credential_json`：`{"app_id":"cli_xxx", "app_secret_encrypted":"enc:xxx"}`（app_secret 为 AES-256-GCM 加密）
- `route_config`：`{"type":"group","group_id":"oc_xxx"}` 或 `{"type":"keyword","keywords":["/改写"]}`
- webhook_url 由系统自动生成：`https://pheromoneai.example.com/api/v1/channels/feishu/{agent_id}`

**Kafka (`channel_type = 'kafka'`)**：
- `credential_json`：`{"bootstrap_servers":"...","topic":"input-topic","group_id":"...","sasl_username":"...","sasl_password_encrypted":"enc:..."}`
- `route_config`：`{"input_mapping":{...},"output_topic":"output-topic"}`（input_mapping 定义 Kafka JSON → Agent 输入的字段映射）

详细 DDL 见 design/08-database-schema.md § 8.3.6。

### 11.4.3 接入流程

```
Agent 详情页 → "渠道" Tab → 启用飞书

1. 用户填飞书应用的 app_id + app_secret
2. 系统生成 webhook URL:
   https://pheromoneai.example.com/api/v1/channels/feishu/agent_3f2a1b8c
3. 用户把 URL 填到飞书应用后台
4. 配置路由: 哪些群 / 哪些关键词触发此 Agent
5. 保存 → Agent status = published → 渠道生效
```

### 11.4.4 Webhook 路由

```
飞书回调 → POST /api/v1/channels/feishu/{agent_id}
  │
  ├─ 1. URL 中的 agent_id → 查 AgentConfig
  ├─ 2. 读 Agent 的 FeishuBinding.app_secret → 飞书 SDK 验签
  ├─ 3. 验签通过 → 提取消息 → 匹配 RouteRule
  ├─ 4. Agent 执行（与普通 run 一样走 runs 表 + Worker）
  └─ 5. 结果通过飞书 API 回复
```

### 11.4.5 Kafka 对接

Kafka Connector 是一个轻量 Pod，不写 runs 表、不加数据库——只做一件事：**消费 Kafka 消息 → 用 Agent 的 AK/SK 签名 → POST 到 Gateway → 等待 Agent 回复 → 发到 output topic。**

```
Kafka Topic (input)
  │
  ▼
Kafka Connector Pod（轻量，无 DB 依赖）
  │
  ├─ ① 消费消息
  ├─ ② input_mapping 转换（Kafka JSON → Agent input）
  ├─ ③ HMAC 签名请求
  │     POST /api/v1/agents/{id}/runs/wait
  │     X-Agent-Id: agent_3f2a1b8c
  │     X-Timestamp: ...
  │     X-Signature: HMAC-SHA256(body + timestamp + nonce + sk)
  ├─ ④ 等待 Agent 完成（Gateway 返回结果）
  └─ ⑤ 发布回复到 output_topic
```

**为什么走 Gateway HTTP 而不是直写 runs 表：**

| | 直写 runs 表 | 走 Gateway HTTP |
|------|:--:|:--:|
| 需要 DB 连接 | ✅ 需要 | ❌ 不需要 |
| 认证/鉴权 | 自己实现 | Gateway 统一处理 |
| 限流/统计 | 自己实现 | Gateway 统一处理 |
| 与其他外部调用一致 | ❌ 特殊路径 | ✅ 同一条路径 |
| Connector 复杂度 | 高 | 低（就是个 HTTP Client） |

**Kafka Connector 职责约定**：

- `KafkaConsumerManager`：管理所有 Agent 的 Kafka Consumer goroutine 生命周期
  - 每 60s 从 Gateway `GET /api/connector/agents`（内部端点，X-Internal-Token 认证）拉取 published + kafka.enabled 的 Agent 列表
  - 新增的 Agent → 启动新的 goroutine；下线的 Agent → 停止对应 goroutine
  - Connector 不直连 DB，只通过 Gateway HTTP API 获取配置（包含解密后的 SASL 密码和 SK，仅对内）
- 单个 Consumer goroutine：
  1. 消费 Kafka 消息，按 `input_mapping` 转换为 Agent 输入
  2. HMAC 签名 → `POST /api/v1/agents/{id}/runs/wait`（同步模式）
  3. 等待 Agent 回复 → 发布到 `output_topic`
  4. 成功后 commit offset；失败不 commit（重启后重新消费）

**Gateway 新增内部端点**：

- `GET /api/connector/agents`：供 Connector 拉取需要 Kafka 的 Agent 列表
  - 认证：`X-Internal-Token`（与 IM Channel 共用）
  - 返回 `agent_id`、`access_key`、`decrypted_sk`（解密后）、Kafka 渠道配置（含解密密码）
  - **注意**：此端点仅对内部 Connector Pod 暴露，不对外

**部署**：

```yaml
# Connector 就是一个 HTTP Client + Kafka Consumer
apiVersion: apps/v1
kind: Deployment
metadata:
  name: kafka-connector
spec:
  replicas: 1
  template:
    spec:
      containers:
        - name: connector
          image: pheromoneai/kafka-connector:v2
          env:
            - name: GATEWAY_URL
              value: "http://gateway-service:8001"
            - name: CONNECTOR_INTERNAL_TOKEN
              valueFrom:
                secretKeyRef:
                  name: internal-auth
                  key: token
          resources:
            requests: {cpu: 100m, memory: 128Mi}
            limits:   {cpu: 500m, memory: 512Mi}
```

**Connector 不存任何凭证。** Kafka SASL 密码和 Agent SK 都是启动时从 Gateway 拉取，只在内存中持有。Gateway 重启不影响——Connector 定期重新拉取 Agent 列表（每 60 秒）。



Agent 详情页内嵌聊天窗口，与正式渠道完全隔离。

```
"测试" Tab
  │
  ├─ 聊天窗口（复用现有 Agent Chat UI）
  ├─ 实时显示: 内容 / 思考 / 步骤 / 工具调用
  ├─ 显示 token 消耗
  ├─ [重置] → 新建 thread
  ├─ [查看 State] → 展开 eino state（调试）
  └─ 测试对话不影响线上，不消耗 API 配额统计
```

## 11.6 API 端点设计

### 11.6.1 Agent 管理（已有，扩展）

| 方法 | 端点 | 说明 |
|------|------|------|
| `GET` | `/api/teams/{tid}/agents` | 列出 Team 下的 Agent（含 status 标签） |
| `POST` | `/api/teams/{tid}/agents` | 在 Team 下创建 Agent |
| `GET` | `/api/agents/{name}` | Agent 详情（含渠道 + API 配置） |
| `PUT` | `/api/agents/{name}` | 更新 Agent |
| `DELETE` | `/api/agents/{name}` | 删除 Agent |
| `POST` | `/api/agents/{name}/publish` | 发布（draft → published） |
| `POST` | `/api/agents/{name}/disable` | 停用（published → disabled） |

### 11.6.2 API 凭证管理（新增）

| 方法 | 端点 | 说明 |
|------|------|------|
| `GET` | `/api/agents/{name}/tokens` | 列出 Token（不返回完整值） |
| `POST` | `/api/agents/{name}/tokens` | 创建 Token，返回完整值（仅此一次） |
| `DELETE` | `/api/agents/{name}/tokens/{id}` | 吊销 Token |
| `GET` | `/api/agents/{name}/access-key` | 查看 AK（不含 SK） |
| `POST` | `/api/agents/{name}/access-key/reveal` | 查看 SK（二次验证） |
| `POST` | `/api/agents/{name}/access-key/reset` | 重置 AK/SK |

### 11.6.3 外部调用 API（新增，独立路径 `/api/v1/`）

| 方法 | 端点 | 认证 | 说明 |
|------|------|------|------|
| `POST` | `/api/v1/agents/{id}/runs/stream` | Bearer / HMAC | 流式执行 |
| `POST` | `/api/v1/agents/{id}/runs/wait` | Bearer / HMAC | 同步执行 |
| `GET` | `/api/v1/agents/{id}/runs/{rid}` | Bearer / HMAC | 查 run 状态 |

### 11.6.4 渠道 Webhook（新增）

| 方法 | 端点 | 说明 |
|------|------|------|
| `POST` | `/api/v1/channels/feishu/{agent_id}` | 飞书回调 |
| `POST` | `/api/v1/channels/wechat/{agent_id}` | 微信回调 |
| `POST` | `/api/v1/channels/dingtalk/{agent_id}` | 钉钉回调 |

### 11.6.5 沙盒测试（新增）

| 方法 | 端点 | 说明 |
|------|------|------|
| `POST` | `/api/agents/{name}/sandbox/runs/stream` | 沙盒测试（JWT，独立 thread，不统计） |

## 11.7 前端设计

```
/workspace
├── /teams                         ← Team 列表 / 创建 Team
├── /teams/{tid}                   ← Team 下的 Agent 列表（卡片式）
├── /teams/{tid}/members           ← Team 成员管理
├── /teams/{tid}/agents/new        ← 创建 Agent（向导）
├── /agents/{name}                 ← Agent 详情页
│   ├── "配置" Tab                 ← SOUL / 模型 / Skills / Tools / MCP
│   ├── "测试" Tab                 ← 内嵌聊天沙盒
│   ├── "渠道" Tab                 ← 飞书 / 微信 / Kafka 配置
│   ├── "API" Tab                  ← Token / AK:SK / curl 示例
│   ├── "日志" Tab                 ← 调用记录 / 错误
│   └── "设置" Tab                 ← 可见性 / owners / 启用停用 / 删除
└── /agents/{name}/chats/{tid}     ← 现有聊天（保留）
```

### Agent 列表卡片

```
┌──────────────────────────────────────────┐
│  🤖 内容改写助手              [已发布]    │
│  Private · owners: 张三, 李四              │
│  ─────────────────────────────────────── │
│  Skills: 3  │  Tools: 2  │  MCP: 1      │
│  今日调用: 156 · 成功率: 98%              │
│  API: ●  │  飞书: ●  │  微信: ○         │
└──────────────────────────────────────────┘
```

## 11.8 凭证加密存储

加密方案：AES-256-GCM，主密钥（32 字节）通过 K8s Secret 注入，不落地代码和日志。

Go 实现使用标准库 `crypto/aes` + `crypto/cipher`（GCM 模式），封装 `Encrypt(plaintext string) (ciphertext string, err error)` / `Decrypt(ciphertext string) (plaintext string, err error)` 两个工具方法。

| 字段 | 存取规则 |
|------|---------|
| `agent_api_tokens.token_hash` | SHA-256 哈希，不存明文；创建时 API 响应中一次性返回完整 token |
| `agents` 表的 AK/SK | `access_key` 明文存储，`secret_key_encrypted` AES-256-GCM 加密；`/reveal` 时解密返回 |
| `agent_channels.credential_json` 中的 `app_secret_encrypted`、`sasl_password_encrypted` | AES-256-GCM 加密存储，验签/连接时解密 |

前端永远不返回明文凭证，仅创建/重置时在 API 响应中返回一次。

## 11.9 与其他模块的关系

| 组件 | 在 Agent 平台中的角色 |
|------|---------------------|
| **05 能力隔离** | 每个 Agent 独立的 Tool / Skill / MCP 配置 |
| **10 身份统一** | 创建者身份 (created_by)、Team 成员身份 |
| **03 Worker** | 无论 Web/API/渠道来，最终都是 Worker 执行 |
| **11 异步回调** | Agent 通过 MCP 调用外部服务后，回调仍然到达 |
| **01 原有痛点** | Agent 平台解决了"不同业务不同 Agent"的隔离问题 |
| **16 产品形态** | Team → Agent 归属模型、RBAC、可见性 |

## 11.10 实施清单

| Phase | 任务 | 工作量 |
|-------|------|--------|
| **Phase 1** | teams / team_members / agent_members 表 DDL | 0.5 天 |
| | Team CRUD API + 前端 | 1 天 |
| **Phase 2** | AgentConfig 扩展（team_id / visibility / owners / status） | 1 天 |
| | 状态流转逻辑（draft → published → disabled） | 1 天 |
| **Phase 3** | Bearer Token CRUD + SHA-256 存储 | 1 天 |
| | AK/SK + HMAC 签名验证 | 0.5 天 |
| | AES-256-GCM 加密工具 | 0.5 天 |
| **Phase 4** | `/api/v1/agents/{id}/runs/stream` 端点 | 1 天 |
| | 认证中间件（Bearer + HMAC 双模式） | 1 天 |
| **Phase 5** | Agent 级渠道配置（飞书/微信/Kafka） | 1.5 天 |
| | Webhook 路由 + 验签 | 1.5 天 |
| **Phase 6** | Agent 详情页（Tab 切换、visibility/owners 管理） | 1.5 天 |
| | Team 管理页 + 凭证管理 UI + 渠道配置 UI | 1.5 天 |

**总计：约 14 天（3 周）**
