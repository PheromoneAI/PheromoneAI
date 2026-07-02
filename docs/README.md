# pheromoneai 设计文档

> 版本：v0.1.0-draft  
> 日期：2026-06-27  
> 状态：产品规划阶段

## 项目定位

pheromoneai 是一个 **Agent 孵化平台**——采用类 GitHub 的 Team → Agent 两层模型，支持 Agent 的创建、配置、测试、发布、监控，以及 Agent 之间的互相发现与调用（A2A）。

**技术栈**：Go (后端/Gateway/Worker) + React/TypeScript (前端) + PostgreSQL + Redis  
**Agent 框架**：eino (CloudWeGo)  
**参考项目**：Dify、eino、deepagents、hermes-agent

## 文档结构

```
docs/
├── README.md                    ← 你在这里
├── TODO.md                      ← 文档缺口跟踪（SDD 启动前的待办）
├── requirements/                ← 需求（做什么，为什么）
│   ├── 01-background.md         ← 背景与定位
│   ├── 02-product-model.md      ← Team→Agent 模型、RBAC、可见性
│   ├── 03-evaluation.md         ← 评估面板需求
│   └── 04-a2a-scenarios.md      ← A2A 场景需求
│
├── design/                      ← 设计（怎么做）
│   ├── 01-architecture-overview.md   ← 架构总览
│   ├── 02-go-project-structure.md    ← Go 工程结构
│   ├── 03-oidc-authentication.md     ← OIDC 登录 + JWT
│   ├── 04-model-management.md        ← Team 级模型配置
│   ├── 05-worker-layer.md            ← Worker 执行层
│   ├── 06-redis-streambridge.md      ← Redis 事件总线 + SSE
│   ├── 07-plugin-system.md           ← Agent 能力隔离
│   ├── 08-database-schema.md         ← 数据库表结构
│   ├── 09-memory-extraction.md       ← 记忆提取与检索
│   ├── 10-async-callback.md          ← 异步回调 + Run 取消
│   ├── 11-agent-platform.md          ← Agent 管理 API + 渠道
│   ├── 12-a2a-protocol.md            ← Agent 间通信协议
│   ├── 13-deployment.md              ← 部署与运维
│   ├── 14-monitoring-logging.md      ← 监控与日志
│   ├── 15-channel-integration.md     ← 飞书/钉钉/企微渠道
│   ├── 16-frontend-architecture.md   ← 前端架构
│   └── 17-rate-limit-quota.md        ← API 限流与配额
│
└── superpowers/                 ← 需求规格书快照
    └── specs/2026-06-27-pheromoneai-requirements.md
```

## 阅读顺序建议

1. **决策者 / PM** → 需求全部 + design/01
2. **后端开发** → 需求全部 + design/01→13
3. **前端开发** → requirements/01-02 + design/01 + design/16
4. **SRE** → design/01 + design/13 + design/14

## MVP v0.1 范围矩阵

每个设计文档对应的实施版本归属。**v0.1 = MVP 必做**，**v0.2 = 后续迭代**，**占位 = 设计先行，实施由 v0.x 决定**。

| 文档 | 模块 | 实施版本 | 备注 |
|------|------|:--------:|------|
| requirements/01-background.md | 背景定位 | — | 说明性文档 |
| requirements/02-product-model.md | Team→Agent 模型 + RBAC | **v0.1** | 全实施 |
| requirements/03-evaluation.md | 评估面板 | **v0.1** | 全实施 |
| requirements/04-a2a-scenarios.md | A2A 场景 | **v0.1** | 全实施 |
| design/01-architecture-overview.md | 架构总览 | **v0.1** | 全实施 |
| design/02-go-project-structure.md | Go 工程结构 | **v0.1** | 全实施 |
| design/03-oidc-authentication.md | OIDC + JWT | **v0.1** | GitHub OIDC，手机号 defer |
| design/04-model-management.md | Team 级模型管理 | **v0.1** | 全实施 |
| design/05-worker-layer.md | Worker 执行层 | **v0.1** | 全实施 |
| design/06-redis-streambridge.md | Redis 事件总线 + SSE | **v0.1** | 全实施 |
| design/07-plugin-system.md | Agent 能力隔离 | **v0.1** | 全实施 |
| design/08-database-schema.md | 数据库表结构 | **v0.1** | 全实施（含 teams/agents/runs/eval_*/memories） |
| design/09-memory-extraction.md | 记忆系统 | **v0.1** | 全实施（eino checkpoint + pgvector） |
| design/10-async-callback.md | 异步回调 + 取消 | **v0.1** | 全实施 |
| design/11-agent-platform.md | Agent 管理 API | **v0.1** | API 全实施；其中渠道相关 API 占位（见 D15） |
| design/12-a2a-protocol.md | A2A 协议 | **v0.1** | 同步 + 异步全实施 |
| design/13-deployment.md | 部署运维 | **v0.1** | 全实施 |
| design/14-monitoring-logging.md | 监控告警 | **v0.1** | 全实施 |
| design/15-channel-integration.md | IM 渠道（飞书/钉钉/企微） | **v0.2** | MVP defer，文档保留 |
| design/16-frontend-architecture.md | 前端架构 | **v0.1** | 全实施 |
| design/17-rate-limit-quota.md | API 限流与配额 | **v0.1** | 全实施 |

**v0.1 显式 defer 项**（设计中不要假设其存在）：

- IM 渠道（飞书 / 钉钉 / 企微）—— D15 整体延后
- Agent 版本管理
- 跨 Team Agent 复制
- 跨公司 A2A / Workspace 多租户

**v0.1 设计补缺项**（已补齐）：

- ~~API 限流配额~~ → 已新增 `design/17-rate-limit-quota.md`
- ~~`users` + `user_identities` 表 DDL~~ → 已补齐于 D3 §3.2.2 和 D8 §8.3.-1


## 术语表

| 术语 | 含义 |
|------|------|
| **Team** | 组织容器，Agent 必须归属于 Team。类似 GitHub Organization |
| **Agent** | 平台上的独立 Agent 实体，属于某个 Team。类似 GitHub Repository |
| **Gateway** | Go 服务，接收 HTTP/渠道请求，写入 runs 表后返回，不经手 Agent 执行 |
| **Worker** | Go 服务 (eino)，通过 Advisory Lock 抢 runs 表任务，执行 Agent 逻辑 |
| **eino** | `github.com/cloudwego/eino`，以 Go 库方式引入 pheromoneai，提供 Agent 构建（`adk.ChatModelAgent`）、Graph 编排（`compose`）、工具/模型接口等能力 |
| **Advisory Lock** | PostgreSQL 事务级互斥锁，实现 thread 级任务互斥 |
| **StreamBridge** | 跨进程事件管道：Worker → Redis Stream → Gateway → SSE → 前端 |
| **A2A** | Agent-to-Agent，Agent 之间互相发现和调用的协议 |
| **A2A Session** | 两个 Agent 之间的协作会话，通过 thread_id 隔离 |
| **Agent Card** | Agent 的能力描述，用于 A2A 运行时发现 |
| **OIDC** | OpenID Connect，用户通过 GitHub 等第三方登录 |
| **Visibility** | Agent 可见性：`private`（仅同 Team）/ `public`（全平台） |

## eino 集成方式

pheromoneai 将 `github.com/cloudwego/eino` 作为 Go 库引入（`go get`，非 fork、非重写）。

主要使用的包：

| 包路径 | 用途 |
|--------|------|
| `github.com/cloudwego/eino/adk` | Agent 构建和运行（`adk.NewChatModelAgent`、`adk.NewRunner`） |
| `github.com/cloudwego/eino/adk/middlewares/skill` | Skill（Markdown 文件）加载 |
| `github.com/cloudwego/eino/compose` | Graph 编排（高级用途） |
| `github.com/cloudwego/eino/components/tool` | 工具接口（`tool.BaseTool`、`tool.InvokableTool`） |
| `github.com/cloudwego/eino/components/model` | 模型接口（`model.BaseChatModel`） |
| `github.com/cloudwego/eino/schema` | 消息类型（`schema.Message`、`schema.StreamReader`） |
| `github.com/cloudwego/eino/callbacks` | 观测/中间件接口（`callbacks.Handler`） |

**注意**：eino 不内置 PostgreSQL CheckpointStore。pheromoneai 需要自行实现 `adk.CheckPointStore` 接口（两个方法：`Get(ctx, id) ([]byte, bool, error)` / `Set(ctx, id, data)`），底层存储为 PostgreSQL。

## 变更记录

| 日期 | 版本 | 变更内容 |
|------|------|----------|
| 2026-06-27 | v0.1.0-draft | pheromoneai 项目初始化；文档从 pheromoneai V2 迁移；需求/设计分离；Go 技术栈切换 |
| 2026-06-28 | v0.1.0-draft | 移除 README 中已完成文档的「待写」标记；新增 TODO.md 跟踪 SDD 启动前缺口；新增 MVP v0.1 范围矩阵 |
