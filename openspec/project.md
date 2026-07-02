# Project Context

## 项目介绍

**PheromoneAI** 是单公司内的 **Agent 孵化平台**，采用类 GitHub 的 Team → Agent 两层模型。让团队可以：

- 创建和管理多个 AI Agent（配置人设、技能、工具、模型）
- 在 Web 沙盒中测试和调试 Agent
- 将 Agent 发布为 API，或通过 A2A 协议被其他 Agent 调用
- 评估 Agent 质量（正确性、幻觉、延迟等）

详细需求见 `docs/requirements/`，技术设计见 `docs/design/`，MVP 范围矩阵见 `docs/README.md`。

## 技术栈

| 层 | 选择 |
|----|------|
| 后端 / Gateway / Worker | **Go 1.26** + gin/echo |
| Agent 引擎 | **eino**（`github.com/cloudwego/eino`，以 go.mod 库依赖方式引入） |
| 前端 | **Ant Design Pro V6 + Umi 4 + React 19 + TypeScript** |
| 数据库 | **PostgreSQL 16** + pgvector |
| 缓存 / 事件总线 | **Redis 7**（Stream + Pub/Sub + Sorted Set） |
| 部署 | Kubernetes + Helm |
| 监控 | Prometheus + Grafana + Loki |
| 日志 | Go `slog` → Loki |
| 认证 | OIDC（GitHub 优先） |

## 架构总览

PheromoneAI 是**四层无状态架构**：

```
Web (React + TS)
  │ HTTP / SSE
  ▼
Gateway (Go)          ← 无状态，水平扩展
  │ 写 runs 表(pending) + SUBSCRIBE Redis
  ▼
PostgreSQL  ◄────────┐
  │ Advisory Lock    │ Worker 心跳 + 状态
  ▼ FOR UPDATE       │
Worker (Go + eino)   │ ← 无状态，水平扩展
  │ XADD + PUBLISH   │
  ▼                  │
Redis Stream/Pub-Sub ┘
```

**关键设计**：Gateway 和 Worker 之间**没有直接网络通信**。PostgreSQL `runs` 表作为任务队列，Redis 作为事件总线，完全解耦。

## eino 集成方式

`github.com/cloudwego/eino` 以 Go 库方式 `go get`，**不 fork、不重写**。

主要使用的包：

| 包 | 用途 |
|----|------|
| `eino/adk` | Agent 构建和运行（`NewChatModelAgent`、`NewRunner`） |
| `eino/adk/middlewares/skill` | Skill（Markdown 文件）加载 |
| `eino/compose` | Graph 编排（高级用途） |
| `eino/components/tool` | 工具接口 |
| `eino/components/model` | 模型接口 |
| `eino/schema` | 消息类型 |
| `eino/callbacks` | 观测/中间件接口 |

**注意**：eino 不内置 PostgreSQL CheckpointStore。PheromoneAI 自行实现 `adk.CheckPointStore` 接口（`Get(ctx, id) ([]byte, bool, error)` / `Set(ctx, id, data)`），底层存储为 PostgreSQL。

## 核心术语

| 术语 | 含义 |
|------|------|
| **Team** | 组织容器，类似 GitHub Organization |
| **Agent** | 平台上的独立 Agent 实体，属于某个 Team，类似 GitHub Repository |
| **Gateway** | Go 服务，接收 HTTP/渠道请求，写入 runs 表后返回，**不执行 Agent** |
| **Worker** | Go 服务（eino），通过 Advisory Lock 抢 `runs` 表任务，执行 Agent 逻辑 |
| **Advisory Lock** | PostgreSQL 事务级互斥锁，实现 thread 级任务互斥 |
| **StreamBridge** | 跨进程事件管道：Worker → Redis Stream → Gateway → SSE → 前端 |
| **A2A** | Agent-to-Agent，Agent 之间互相发现和调用的协议 |
| **Agent Card** | Agent 的能力描述，用于 A2A 运行时发现 |
| **B 端用户** | 通过 Web 登录 PheromoneAI 后台的运营/开发者，认证用 JWT，主键 `user_id` |
| **C 端用户** | 通过 IM 渠道与 Agent 对话的终端用户，主键 `uid`（来自 `user_mappings`） |
| **Visibility** | Agent 可见性：`private`（仅同 Team）/ `public`（全平台） |

## 项目代码结构

后端按 Go 标准布局：

```
cmd/
├── gateway/      # Gateway 服务入口
└── worker/       # Worker 服务入口

internal/
├── gateway/      # Gateway 层（HTTP handler、SSE、OIDC、JWT、RBAC、限流）
│   ├── handler/
│   ├── middleware/
│   └── server.go
├── worker/       # Worker 层（任务调度、eino runner、心跳）
│   ├── pool.go
│   ├── runner.go
│   └── checkpoint/   # PostgreSQL CheckpointStore 实现
├── store/        # 数据访问层（PG / Redis）
│   ├── pg/
│   └── redis/
├── auth/         # OIDC + JWT
├── eval/         # 评估引擎
├── memory/       # 记忆提取与检索
├── a2a/          # A2A 协议
├── streambridge/ # Redis Stream 桥接
├── plugin/       # Skill/MCP/Tool Group 注册表
└── model/        # 业务模型类型

pkg/              # 可被外部引用的工具
configs/          # 部署配置模板
migrations/       # SQL 迁移脚本
web/              # React 前端
```

前端：详见 `docs/design/16-frontend-architecture.md`。

## 数据库设计要点

详见 `docs/design/08-database-schema.md`。要点：

- **任务队列即数据表**：`runs` 表既存执行记录又是任务队列，Worker 用 `Advisory Lock + SELECT FOR UPDATE SKIP LOCKED` 抢任务，无需外部 MQ
- **JSONB 优先**：动态配置（Agent 配置、渠道凭证、断言规则）用 JSONB，避免频繁改表
- **pgvector 做记忆**：fact 类记忆向量化存 `agent_memories.embedding`，混合检索（关键词 + 向量 + RRF 融合）
- **B/C 端身份隔离**：`users` + `user_identities`（B 端，对应 `user_id`）和 `user_mappings`（C 端，对应 `uid`）严格分离
- **软删除**：核心业务表都有 `deleted_at` 字段，删除走 N 天保留 + 定时清理（参考 GitLab project）

## 编码约定

### Go 约定

- **模块结构**：`internal/{layer}/{feature}/`，跨 feature 共享通过接口
- **接口在使用方定义**：消费者声明接口，提供方实现，方便 mock
- **错误处理**：领域错误用 sentinel error（`store.ErrNoTask`），中间件统一映射 HTTP 状态码
- **日志**：`slog` + 结构化字段（`slog.Info("run started", "run_id", id, "agent_id", aid)`），禁止 `fmt.Printf` 调试日志进主分支
- **配置**：`config.yaml`（基础设施级）+ DB `company_config` 表（业务级运行时可改）
- **测试**：Worker / Gateway 双层都需有 integration test 命中真实 PG/Redis（不 mock 数据库，参考 ai-companion 教训）

### 命名约定

- 表名：`snake_case`，复数（`agents`、`team_members`）
- 主键：`{resource}_id`，如 `agent_id`、`run_id`，类型 `VARCHAR(64)`
- 索引：`ix_{table}_{purpose}`，部分索引明确 WHERE 条件
- API 路径：`/api/{resource}/{id}/{action}`，RESTful 风格
- Go 包名：`snake_case` 不带前缀（`gateway`、`worker`），文件名同包名

### 注释

- 默认**不写注释**；只在 WHY 非显然时加（隐藏约束、subtle invariant、workaround）
- 公开 API（HTTP handler、跨包接口）写 godoc：一句话说明用途
- 复杂 SQL（A2A 调用链、记忆混合检索）加 SQL 内注释解释意图

### Git 约定

- 分支：`feature/`、`bugfix/`、`hotfix/`
- Commit message：Conventional Commits（`feat(worker): ...`、`fix(gateway): ...`）

## MVP v0.1 范围

**做**：
- 多 Team + RBAC（Team/Agent 双层）
- Agent CRUD + 全配置（SOUL/Skill/MCP/Tool Group/模型）
- Team 级模型管理（API Key 加密存储）
- Web 沙盒测试（聊天 + 思考步骤 + 工具调用可见）
- Agent 发布（自动生成 AK/SK + Bearer Token + API 端点）
- A2A Agent 间发现与调用（同步 + 异步）
- 评估面板（多轮场景、断言、LLM Judge、对比）
- 监控（Prometheus + Grafana + Loki）+ 告警
- 完整记忆系统（eino checkpoint + 跨会话记忆提取 + pgvector）
- OIDC GitHub 登录
- 平台管理员（DB 内置，支持多登录方式绑定）
- Agent 复制、导入导出、删除（软删除+定时清理）
- API 限流配额（总 Token / 每用户每日/小时 / RPM）

**不做（v0.2+）**：
- IM 渠道（飞书/钉钉/企微）
- Agent 版本管理
- 跨 Team Agent 复制
- 跨公司 A2A / Workspace 多租户

## 外部依赖

- **PostgreSQL 16+**：含 pgvector 扩展
- **Redis 7+**：Stream + Pub/Sub
- **S3/MinIO**：Skill ZIP 包存储
- **GitHub OAuth App**：OIDC 登录
- **LLM Providers**：OpenAI / Anthropic / 阿里通义 / 本地 BGE-M3 等（Team 级配置 API Key）

## 参考项目

| 项目 | 借鉴 |
|------|------|
| **Dify** | 产品形态：Workspace → App 工作流 |
| **eino (CloudWeGo)** | Agent 引擎库 |
| **hermes-agent** | 内部已有系统的运行时架构参考（Gateway/Worker 分离、任务队列） |
| **deepagents** | SubAgent 机制、A2A 协议设计 |

---

## 技术选型原则

1. **生产级 0-1 项目，不是玩具**：选成熟、社区主流、有商业背书的库，不重复造轮子
2. **优先官方 / 大厂出品**：Go 标准库 > 阿里/字节开源 > 知名独立维护 > 个人项目
3. **业务组件用模板框架**：前端 Ant Design Pro V6（蚂蚁出品，国内中后台事实标准），后端复用 Gin / pgx / go-redis / coreos OIDC 等成熟库
4. **避免 alpha / beta 版本**：除非别无选择，全部用 stable
5. **避免单依赖锁死**：Provider / Adapter 接口预留切换空间（如 LLM Provider、StreamBridge backend）
6. **每个 proposal 写选型对比表**：列出候选 + 选用理由，便于 review

## 产品 / UX 原则

### 简单高效

- **能有默认就默认**：表单字段尽量有合理 default value，用户不填也能用
- **能后置就后置**：能 publish 时校验的不要在 draft 创建时校验
- **关键属性必有 tooltip**：可见性、配额、模型选择、Skill / MCP 关联等关键字段，UI 上都要有 `?` 图标提供说明
- **减少必填**：name + SOUL + visibility 三项就能创建 Agent draft

### 清晰

- 错误信息要明确：不要"出错了"，要"模型 X 已被禁用，请联系 Team Admin"
- 状态显示明确：published/disabled/archived 三色徽章 + 文字
- 配额 / 用量 / Token 等数字带单位和说明

### 页面布局统一

所有业务页面 **强制** 用以下模式：

| 页面类型 | 布局 |
|---------|------|
| 列表页 | `ProPageContainer` + 顶部搜索表单 + `ProTable` + 工具栏（刷新 / 列设置） |
| 详情页 | `ProPageContainer` + Tabs（按 spec 定义的 Tab 顺序） |
| 表单 | `ModalForm`（简单）或 `DrawerForm`（复杂） |
| 信息展示 | `ProDescriptions` 按区块分组 |
| 仪表盘 | `StatisticCard` + 图表（@ant-design/charts） |

## 设计审美原则

参考飞书 / 钉钉 / 阿里云后台，**符合中国用户审美**：

### 颜色规范

```
主色 Primary:     #1677FF    (AntD 默认蓝，中国互联网产品主流色)
成功:             #22C55E
警告:             #F59E0B
错误:             #EF4444
背景:             #F5F7FA    (浅灰偏冷)
卡片:             #FFFFFF + 1px border #EBEEF5
文字:             主 #1F2937 / 辅 #6B7280 / 弱 #9CA3AF
```

### 避坑清单（少 AI 味）

- ❌ **不用紫色 / 渐变背景**（OpenAI / Anthropic 风格，AI 味重）
- ❌ **不用全黑 dark mode 默认**（国内中后台偏好浅色）
- ❌ **不用过度圆角**（borderRadius 用 6，不用 12+）
- ❌ **不用花哨动画 / 粒子效果**
- ❌ **不用大量插画 / emoji 装饰**（专业场景）
- ✅ **信息密度高**（中国用户偏好，Table size="middle" 而非 large）
- ✅ **优先系统中文字体**：`"PingFang SC", "Microsoft YaHei"` 在 Inter 前

### 字体栈

```css
font-family:
  -apple-system, BlinkMacSystemFont,
  "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei",
  "Helvetica Neue", Helvetica, Arial, sans-serif;
```

不用单独引入 Inter / Roboto，系统字体已能保证中英文渲染质量。

## 重要约束

1. **Agent 是组织资产，不是个人工具**：Agent 必须归属 Team，`created_by` 仅审计字段
2. **Gateway/Worker 严格分离**：Gateway 不执行 Agent，Worker 不接入网络请求
3. **生产/评估隔离**：评估通过 thread_id 前缀（`eval-...`）和 `metadata_json.eval=true` 隔离，不计入配额
4. **eino 是依赖，不是 fork**：所有 PheromoneAI 特有能力（PG CheckpointStore、StreamBridge、Memory）走 callback/middleware 接口扩展
5. **不重复造轮子**：成熟库优先（pgx 而非自实现连接池、AntD Pro 而非自拼 Layout）
