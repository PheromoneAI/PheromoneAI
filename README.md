# PheromoneAI

[![CI](https://github.com/PheromoneAI/pheromoneai/actions/workflows/ci.yml/badge.svg)](https://github.com/PheromoneAI/pheromoneai/actions/workflows/ci.yml)
[![Release](https://github.com/PheromoneAI/pheromoneai/actions/workflows/release.yml/badge.svg)](https://github.com/PheromoneAI/pheromoneai/actions/workflows/release.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go)](https://golang.org)
[![React](https://img.shields.io/badge/React-19-61DAFB?logo=react)](https://reactjs.org)

> 多 Agent 协作平台，支持多租户（Team）。采用类 GitHub 的 Team → Agent 两层模型，让团队创建、测试、发布和评估 AI Agent。

## ✨ 特性

PheromoneAI 提供完整的 Agent 生命周期管理：

- **🏢 多租户支持** - Team → Agent 两层组织模型，支持团队协作和权限管理
- **🤖 Agent 管理** - 完整的 CRUD、生命周期管理（草稿→发布→禁用→归档）
- **🧪 Web 沙盒** - 实时测试和调试 Agent，支持 SSE 流式输出
- **🔗 A2A 协议** - Agent 之间互相发现和调用，支持同步/异步模式
- **📊 评估系统** - Agent 质量评估（正确性、幻觉、延迟等指标）
- **🔐 安全认证** - OIDC 登录、AK/SK + Bearer Token、双层 RBAC
- **📦 多渠道接入** - 支持 IM 渠道（飞书/钉钉/企微）和 REST API
- **🎯 模型管理** - Team 级模型池，支持多种 LLM Provider
- **💾 记忆系统** - 基于 pgvector 的向量检索记忆

## 架构

PheromoneAI 后端按职责拆为 **4 个独立 Go binary**，共享 `internal/` 包，单仓库单 release：

| Binary | 职责 | 端口 | 鉴权域 |
|--------|------|:----:|--------|
| `admin` | B 端后台 API（Team / Agent / Skill / 凭证 / 评估 / 沙盒） | 8080 | JWT (OIDC) |
| `gateway` | 外部入口（`/api/v1/*`、`/a2a/*`、`/share/*`、MCP 回调） | 8081 | Bearer / HMAC / Service Token |
| `worker` | eino 执行引擎，无业务 HTTP | 8090 | — |
| `cronjobs` | K8s CronJob 触发的定时任务 | — | — |

完整路由归属表与部署拓扑见 [`openspec/ARCHITECTURE.md`](openspec/ARCHITECTURE.md)。

```
Web (React) ──HTTP/SSE──▶ admin ──┐
External ──Bearer/HMAC──▶ gateway ┤
                                   ├──▶ PostgreSQL (runs 队列 + 配置 + 记忆向量)
                                   │       ▲
                                   │   Advisory Lock
                                   │       │
                            worker (eino) ──▶ Redis Stream ──▶ admin/gateway ──SSE──▶ 前端
```

## 技术栈

| 层 | 选择 |
|----|------|
| 后端 | Go 1.26 + Gin |
| Agent 引擎 | [eino](https://github.com/cloudwego/eino)（库依赖方式引入） |
| 前端 | Ant Design Pro V6 + Umi 4 + React 19 + TypeScript |
| 数据库 | PostgreSQL 16 + pgvector |
| 缓存 / 事件总线 | Redis 7（Stream + Pub/Sub + Sorted Set） |
| 部署 | Kubernetes + Helm |
| 监控 | Prometheus + Grafana + Loki |

## 目录结构

```
pheromoneai/
├── cmd/            # 四个 binary 入口：admin / gateway / worker / cronjobs
├── internal/       # 不对外暴露的实现（编译器强制）
├── pkg/            # 可被外部 import 的工具（version 等）
├── configs/        # 部署配置模板（YAML）
├── migrations/     # SQL 迁移脚本
├── scripts/        # 运维脚本
├── test/           # 集成测试 fixtures
├── docs/           # 设计文档与需求
├── openspec/       # spec-driven 工作流（change proposals / specs）
└── web/            # React 前端（由 bootstrap-web-skeleton 创建）
```

## 🚀 快速开始

### 前置依赖

- Go 1.26+
- Make
- PostgreSQL 16（含 pgvector）、Redis 7（运行时需要，开发可选）

### 构建

```bash
make tools     # 安装 golangci-lint / migrate / sqlc / mockgen / goimports（首次）
make build     # 编译四个 binary 到 bin/
make lint      # 静态检查
make test      # 单元测试 + 覆盖率
make integration-test  # 集成测试（需 Docker，启动临时 PG/Redis 容器）
```

### 运行

```bash
./bin/admin    --version
./bin/gateway  --version
./bin/worker   --version
./bin/cronjobs --version
```

### 前端（Web 管理后台）

前端工程在 `web/`，基于 Ant Design Pro V6 + Umi 4 + React 19 + TypeScript（pnpm 9 / Node 20）：

```bash
make web-install   # cd web && pnpm install（首次）
make web-dev       # 启动 dev server（:8000，代理 /api /share → admin:8080）
make web-build     # 生产构建 → web/dist/（含 sourcemap）
make web-lint      # eslint
make web-typecheck # tsc --noEmit
make web-test      # vitest
```

dev 模式下前端代理 `/api/*`、`/share/*` 到 admin（:8080），需先启动 `./bin/admin`。
前端选型与设计审美约束见 [`web/README.md`](web/README.md) 与 [`docs/design/16-frontend-architecture.md`](docs/design/16-frontend-architecture.md)。

### 如何配置

配置分层（优先级从低到高）：`configs/default.yaml` → `configs/{PHEROMONEAI_ENV}.yaml` → `PHEROMONEAI_*` 环境变量 → `--config <path>`。

```bash
# 1. 复制环境变量模板并填入密钥（密钥禁止写入 YAML）
cp configs/.env.example .env
#   编辑 .env：PHEROMONEAI_DATABASE_PASSWORD / PHEROMONEAI_JWT_SECRET 等

# 2. 选择环境（对应 configs/{env}.yaml 覆盖）
export PHEROMONEAI_ENV=development   # development | staging | production

# 3. 启动（自动加载 configs/default.yaml + 环境覆盖 + env vars）
./bin/gateway
#   或显式指定配置文件（替换 YAML 基底，env vars 仍叠加）
./bin/gateway --config /etc/pheromoneai/gateway.yaml
```

- **密钥类字段**（DB 密码、JWT secret、加密主密钥、API Key）**仅从环境变量注入**，YAML 中误写会触发 WARN。
- 启动期 fail-fast：缺关键字段直接退出码 2，不监听端口。
- 完整字段说明见 [`docs/operations.md`](docs/operations.md)。

#### 生成开发环境测试密钥

`admin` / `gateway` 启动需要 JWT secret + AES 加密主密钥；`worker` 仅需加密主密钥。开发环境用以下命令生成（**不要用于生产**）：

```bash
export PHEROMONEAI_JWT_SECRET="$(openssl rand -base64 48)"          # >= 32 字符
export PHEROMONEAI_CRYPTO_ENCRYPTION_KEY="$(openssl rand -base64 32)" # base64(32 字节)
```

`PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` 必须 base64 解码后恰好 32 字节，否则启动报 `bad_encryption_key`；`PHEROMONEAI_JWT_SECRET` 少于 32 字符报 `weak_jwt_secret`。dev 环境允许占位符，生产环境（`app.env=production`）禁止占位符（`weak_crypto_secret`）。

#### 配置 OIDC（本地开发）

admin 启动需要 OIDC 凭证（支持多种身份提供商，如 GitHub、GitLab 等）：

1. 在你的 OIDC Provider 处创建 OAuth 应用
2. **Authorization callback URL** 填 `http://localhost:8080/api/auth/callback`（本地开发）
3. 拿到 Client ID / Client Secret，export：
   ```bash
   export PHEROMONEAI_AUTH_OIDC_CLIENT_ID="<client id>"
   export PHEROMONEAI_AUTH_OIDC_CLIENT_SECRET="<client secret>"
   export PHEROMONEAI_AUTH_OIDC_REDIRECT_URL="http://localhost:8080/api/auth/callback"
   ```
4. （可选）首次部署绑 Admin：`export PHEROMONEAI_AUTH_BOOTSTRAP_ADMIN_SUBJECT="<你的用户 ID>"`，首次登录会绑到 seed 的 `u_admin`。

如果需要公网回调地址调试，用 `ngrok http 8080` 把本地映射到公网域名，再把回调 URL 改为 ngrok 域名。

#### 权限矩阵（Team / Agent 双层 RBAC）

admin 的受保护路由用双层 RBAC（`internal/rbac`）：

| 角色 | Team 级 | Agent 级 |
|------|---------|----------|
| 平台 Admin | 全放行（短路，不查 DB） | 全放行 |
| Team Owner | owner | 对 Team 内所有 Agent 有 admin（短路 Agent 级 RBAC） |
| Team Admin | admin | 仅显式 agent_members 授权 |
| Team Member | member | 仅显式 agent_members 授权 |
| Agent admin/write/read | — | admin / write / read（按中间件允许列表） |
| 无角色 | `team_role_denied` (403) | `agent_role_denied` (403) |

- `RequireTeamRole(roles...)` 从 URL `team_id`/`tid` 取 team；`RequireAgentRole(roles...)` 从 `agent_id`/`agent_name`/`name` 取 agent（name 带 team 段时按 team 限定，否则跨 team 歧义返回 `agent_name_ambiguous`）。
- RBAC 查询带 30s LRU 缓存；成员变更后 handler 调 `InvalidateTeam`/`InvalidateAgent` 失效。
- 403 响应仅返回错误码，不泄露当前/期望角色。

### Team API

admin 提供完整的 Team 管理接口（`internal/team`），均挂载在 JWT 保护组下，子路由按 RBAC 矩阵守卫。完整端点表见 [`docs/api.md`](docs/api.md#team)。

```bash
# 创建 Team（创建者自动成为 owner，事务内同时写 teams + team_members）
curl -X POST http://localhost:8080/api/teams \
  -H "Authorization: Bearer $JWT" -H "Content-Type: application/json" \
  -d '{"name":"Alpha","description":"my team","avatar":"https://example.com/a.png"}'
# → 201 {"team_id":"team-abc123","name":"Alpha","role":"owner","member_count":1,"agent_count":0,...}

# 列出我所属的 Team
curl http://localhost:8080/api/teams -H "Authorization: Bearer $JWT"

# 添加成员（admin 不能授予 owner 角色；授予后立即失效 RBAC 缓存）
curl -X POST http://localhost:8080/api/teams/team-abc123/members \
  -H "Authorization: Bearer $JWT" -H "Content-Type: application/json" \
  -d '{"user_id":"u_bob","role":"member"}'

# 首登引导：判断登录后跳 /onboarding 还是 /teams
curl http://localhost:8080/api/onboarding -H "Authorization: Bearer $JWT"
# → {"has_team":false,"team_count":0,"suggestion":"create_team"}
```

关键约束：
- 删除 Team 前 Team 下须无未软删 Agent，否则 `409 team_has_agents`；删除仅置 `deleted_at`，30 天后由 cronjob 物理清理。
- 最后一个 Owner 不可降级/移除（`409 last_owner`），平台 Admin 可经 `POST /api/admin/teams/:tid/owner` 指派新 Owner 兜底。
- 成员变更（增/改/删）后 handler 同步调 `rbac.InvalidateTeam`，被踢用户立即失去访问（不等 30s TTL）。

### Agent API

admin 提供完整的 Agent 平台接口（`internal/agent`）：CRUD、生命周期（draft → published → disabled → archived）、复制、导入导出。均挂载在 JWT 保护组下，子路由按 RBAC 矩阵守卫。完整端点表见 [`docs/api.md`](docs/api.md#agent)。

```bash
# 创建 Agent（事务内同时写 agents + agent_members(admin)，创建者立即拥有完整权限）
curl -X POST http://localhost:8080/api/teams/team-abc123/agents \
  -H "Authorization: Bearer $JWT" -H "Content-Type: application/json" \
  -d '{"name":"rewriter","soul":"你是一个改写助手","visibility":"private"}'
# → 201 {"agent_id":"agent-...","status":"draft","visibility":"private",...}

# 列出 Team 内 Agent（支持 ?status=published&q=keyword&page=1&page_size=20，默认 updated_at DESC）
curl http://localhost:8080/api/teams/team-abc123/agents -H "Authorization: Bearer $JWT"

# 发布（首次发布经 credentials hook 生成 AK/SK + Bearer Token，响应含 display_once=true）
curl -X POST http://localhost:8080/api/agents/rewriter/publish -H "Authorization: Bearer $JWT"

# 导出为可移植 JSON（引用按 name+version，不导出凭证/记忆/历史）
curl http://localhost:8080/api/agents/rewriter/export -H "Authorization: Bearer $JWT" -o rewriter.json
# 导入到目标 Team（校验 schema_version + 引用存在性，未匹配项 422）
curl -X POST http://localhost:8080/api/teams/team-abc123/agents/import \
  -H "Authorization: Bearer $JWT" -F "file=@rewriter.json"
```

| 端点 | 方法 | 守卫 | 说明 |
|------|------|------|------|
| `/api/teams/:tid/agents` | POST | RequireTeamRole(owner/admin/member) | 创建 Agent（默认 draft/private） |
| `/api/teams/:tid/agents` | GET | RequireTeamRole(owner/admin/member) | 列表（替换占位，支持过滤分页） |
| `/api/teams/:tid/agents/import` | POST | RequireTeamRole(owner/admin/member) | 导入导出 JSON |
| `/api/agents/public` | GET | JWT（任意登录用户） | 平台公开 Agent 目录（不泄露 SOUL/配置） |
| `/api/agents/:name` | GET | RequireAgentRole(admin/write/read) | 详情 |
| `/api/agents/:name` | PATCH | RequireAgentRole(admin/write) | 改配置（visibility 需 admin/owner） |
| `/api/agents/:name` | DELETE | RequireAgentRole(admin) | 软删除（立即不可见） |
| `/api/agents/:name/publish\|disable\|archive\|restore` | POST | RequireAgentRole(admin[/write]) | 生命周期转移 |
| `/api/agents/:name/duplicate` | POST | RequireAgentRole(admin) | 复制（新 Agent 为 draft/private） |
| `/api/agents/:name/export` | GET | RequireAgentRole(admin/write/read) | 导出 |

关键约束：
- `name` 在 Team 内唯一（部分唯一索引 `WHERE deleted_at IS NULL`）；重复创建直接让 PG 抛 23505 → `409 agent_name_taken`（不预 SELECT 避免竞态）。
- 状态机非法转移返回 `409 invalid_status_transition`，body 含 `current_status` + `requested_action`；archived 不能直接 publish，须 restore 回 draft。
- publish 前置校验：`soul` 非空（`422 soul_required`）、`model_name`（若指定）对应 `team_models` 存在且 enabled（`422 model_not_available`）。
- PATCH 仅改业务字段白名单；`agent_id/team_id/status/created_by/deleted_at` 被静默忽略，status 只能走生命周期端点。
- 软删除后立即从所有列表/详情消失；30 天后由 cronjob 物理清理（Phase 10）。
- 复制不带凭证/记忆/历史 runs，仅复制 SOUL/模型/关联表（skills/mcp），新 Agent 为 draft/private 需重新发布；跨 Team 复制 v0.1 返回 `501 cross_team_duplicate_not_supported`。
- 修改 `tool_groups` 后调 `loader.Invalidate` + Redis PUBLISH 跨进程失效（status 变更不触发能力缓存失效）。

### Model API

Team Admin 在 `team_models` 表管理模型池（API Key 经 AES-256-GCM 加密存储，响应仅返回 `api_key_preview` 脱敏预览）。均挂载在 `RequireTeamRole` 守卫下：

```bash
# 创建模型（owner/admin；provider 必须是已注册的 anthropic/openai/qwen 之一）
curl -X POST http://localhost:8080/api/teams/team-abc123/models \
  -H "Authorization: Bearer $JWT" -H "Content-Type: application/json" \
  -d '{"name":"Claude Sonnet","provider":"anthropic","model_name":"claude-sonnet-4-6","api_key":"sk-ant-xxx"}'
# → 201 {"id":"tm-abc123","api_key_preview":"sk-…xxxx"}

# 列出 Team 模型（owner/admin/member；返回 api_key_preview，不含明文/密文）
curl http://localhost:8080/api/teams/team-abc123/models -H "Authorization: Bearer $JWT"

# 修改模型（轮换 api_key、调默认参数、禁用；provider 不可改）
curl -X PATCH http://localhost:8080/api/teams/team-abc123/models/tm-abc123 \
  -H "Authorization: Bearer $JWT" -H "Content-Type: application/json" \
  -d '{"api_key":"sk-ant-new","enabled":false}'

# 删除模型（被 Agent 引用时 409 model_in_use，body 列出引用 Agent）
curl -X DELETE http://localhost:8080/api/teams/team-abc123/models/tm-abc123 -H "Authorization: Bearer $JWT"
```

关键约束：
- `provider` 创建后不可改（`400 provider_immutable`）；要换 provider 新建模型。
- 删除前若有未软删 Agent 引用该模型，返回 `409 model_in_use`（body 含前 20 条引用 Agent）；删模型会把 `agents.model_name` 置空（FK ON DELETE SET NULL）。
- 配置变更后 handler 调 `loader.Invalidate(id)`，Worker 的 Provider 实例缓存（256 条 / 60s TTL）立即失效，下次 run 重新解密 + 实例化。
- v0.1 Provider `Chat`/`ChatStream` 为 stub（`ErrNotImplemented`），Phase 6 接入 eino 后真正可调。

### 本地起 PG / Redis

仓库根提供 `docker-compose.yml`，一键起 PostgreSQL 16（含 pgvector）+ Redis 7：

```bash
docker compose up -d                    # 启动 pg + redis
export DATABASE_URL="pgx5://pheromoneai:pheromoneai@localhost:5432/pheromoneai?sslmode=disable"
make migrate-up                         # 应用迁移（启用 vector / uuid-ossp 扩展）
```

对应的 `.env` 片段（密钥仅 env 注入）：

```bash
PHEROMONEAI_DATABASE_HOST=localhost
PHEROMONEAI_DATABASE_PORT=5432
PHEROMONEAI_DATABASE_NAME=pheromoneai
PHEROMONEAI_DATABASE_USER=pheromoneai
PHEROMONEAI_DATABASE_PASSWORD=pheromoneai
PHEROMONEAI_REDIS_URL=redis://localhost:6379/0
```

> 生产环境 `database.sslmode` 须为 `require` / `verify-ca` / `verify-full`，`disable` 在 `app.env=production` 下会被拒绝。迁移与 sqlc 命令详见 [`docs/operations.md`](docs/operations.md#数据库与迁移)。

## 快速部署

生产用 Helm chart 一键部署 4 个 binary + Postgres/Redis/MinIO/Pushgateway：

```bash
cd deploy/helm/pheromoneai
helm dependency build

helm install pheromoneai . --namespace pheromoneai --create-namespace \
  --set secrets.jwt_secret=$(openssl rand -hex 32) \
  --set secrets.model_encryption_key=$(openssl rand -base64 32) \
  --set secrets.database_password=$(openssl rand -hex 16) \
  --set secrets.redis_password=$(openssl rand -hex 16) \
  --set admin.ingress.host=pheromoneai.example.com \
  --set gateway.ingress.host=api.pheromoneai.example.com
```

admin / gateway 独立 image tag，支持独立发布节奏（admin 高频迭代不影响 gateway）：

```bash
helm upgrade pheromoneai deploy/helm/pheromoneai --reuse-values --set admin.image.tag=0.1.0-rc.5
```

完整部署流程、Secrets 管理、外部托管依赖、扩缩说明见 [`docs/deployment.md`](docs/deployment.md)。监控 / 日志 / 告警速查见 [`docs/observability.md`](docs/observability.md)，故障处置见 [`docs/runbook/`](docs/runbook/)。

## 🤝 贡献

欢迎贡献！请查看 [`CONTRIBUTING.md`](CONTRIBUTING.md) 了解：
- 分支命名规范
- Commit message 规范
- PR 流程
- 代码风格指南

## 📚 文档

- **用户文档** - [`docs/`](docs/) 目录包含完整的设计文档和需求规格
- **API 文档** - [`docs/api.md`](docs/api.md) - REST API 端点说明
- **部署指南** - [`docs/deployment.md`](docs/deployment.md) - 生产环境部署
- **运维手册** - [`docs/operations.md`](docs/operations.md) - 运维操作指南
- **故障排查** - [`docs/runbook/`](docs/runbook/) - 常见问题处理

## 🗺️ 路线图

- [ ] v0.1 - MVP（当前开发中）
  - [x] Team/Agent 双层模型
  - [x] OIDC 认证
  - [x] Agent CRUD 和生命周期
  - [x] Web 沙盒测试
  - [x] A2A 协议基础
  - [ ] 评估面板
  - [ ] IM 渠道集成

- [ ] v0.2
  - [ ] Agent 版本管理
  - [ ] 跨 Team Agent 复制
  - [ ] 更多 IM 渠道支持
  - [ ] Agent 市场

## 📄 License

MIT License - see [`LICENSE`](LICENSE) for details.

## 🙏 致谢

感谢以下开源项目：
- [eino](https://github.com/cloudwego/eino) - Agent 引擎框架
- [Gin](https://github.com/gin-gonic/gin) - Web 框架
- [Ant Design Pro](https://pro.ant.design/) - 前端框架
- [PostgreSQL](https://www.postgresql.org/) - 数据库
- [Redis](https://redis.io/) - 缓存和事件总线
