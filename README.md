# agentmesh

[![CI](https://github.com/agentmesh/agentmesh/actions/workflows/ci.yml/badge.svg)](https://github.com/agentmesh/agentmesh/actions/workflows/ci.yml)
[![Release](https://github.com/agentmesh/agentmesh/actions/workflows/release.yml/badge.svg)](https://github.com/agentmesh/agentmesh/actions/workflows/release.yml)

> 单公司内的 Agent 孵化平台。类 GitHub 的 Team → Agent 两层模型，让团队创建、测试、发布和评估 AI Agent。

agentmesh 让团队可以：

- 创建和管理多个 AI Agent（配置人设、技能、工具、模型）
- 在 Web 沙盒中测试和调试 Agent
- 将 Agent 发布为 API，或通过 A2A 协议被其他 Agent 调用
- 评估 Agent 质量（正确性、幻觉、延迟等）

## 架构

agentmesh 后端按职责拆为 **4 个独立 Go binary**，共享 `internal/` 包，单仓库单 release：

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
agentmesh/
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

## 快速开始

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

配置分层（优先级从低到高）：`configs/default.yaml` → `configs/{AGENTMESH_ENV}.yaml` → `AGENTMESH_*` 环境变量 → `--config <path>`。

```bash
# 1. 复制环境变量模板并填入密钥（密钥禁止写入 YAML）
cp configs/.env.example .env
#   编辑 .env：AGENTMESH_DATABASE_PASSWORD / AGENTMESH_JWT_SECRET 等

# 2. 选择环境（对应 configs/{env}.yaml 覆盖）
export AGENTMESH_ENV=development   # development | staging | production

# 3. 启动（自动加载 configs/default.yaml + 环境覆盖 + env vars）
./bin/gateway
#   或显式指定配置文件（替换 YAML 基底，env vars 仍叠加）
./bin/gateway --config /etc/agentmesh/gateway.yaml
```

- **密钥类字段**（DB 密码、JWT secret、加密主密钥、API Key）**仅从环境变量注入**，YAML 中误写会触发 WARN。
- 启动期 fail-fast：缺关键字段直接退出码 2，不监听端口。
- 完整字段说明见 [`docs/operations.md`](docs/operations.md)。

#### 生成开发环境测试密钥

`admin` / `gateway` 启动需要 JWT secret + AES 加密主密钥；`worker` 仅需加密主密钥。开发环境用以下命令生成（**不要用于生产**）：

```bash
export AGENTMESH_JWT_SECRET="$(openssl rand -base64 48)"          # >= 32 字符
export AGENTMESH_CRYPTO_ENCRYPTION_KEY="$(openssl rand -base64 32)" # base64(32 字节)
```

`AGENTMESH_CRYPTO_ENCRYPTION_KEY` 必须 base64 解码后恰好 32 字节，否则启动报 `bad_encryption_key`；`AGENTMESH_JWT_SECRET` 少于 32 字符报 `weak_jwt_secret`。dev 环境允许占位符，生产环境（`app.env=production`）禁止占位符（`weak_crypto_secret`）。

#### 配置 GitHub OAuth App（本地开发）

admin 启动还需要 GitHub OAuth 凭证（admin 是唯一 OIDC consumer）：

1. GitHub → `Settings → Developer settings → OAuth Apps → New OAuth App`。
2. **Authorization callback URL** 填 `http://localhost:8080/api/auth/callback`（GitHub 允许 localhost 具体端口，不支持通配）。
3. 拿到 Client ID / Client Secret，export：
   ```bash
   export AGENTMESH_AUTH_OIDC_CLIENT_ID="<client id>"
   export AGENTMESH_AUTH_OIDC_CLIENT_SECRET="<client secret>"
   export AGENTMESH_AUTH_OIDC_REDIRECT_URL="http://localhost:8080/api/auth/callback"
   ```
4. （可选）首次部署绑 Admin：`export AGENTMESH_AUTH_BOOTSTRAP_ADMIN_GITHUB_SUBJECT="<你的 GitHub 数字 id>"`，首次登录会绑到 seed 的 `u_admin`。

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
- `GET /api/teams/:tid/agents` 为 Phase 5 占位，返回空分页；URL/中间件/错误码已稳定，前端可先行上线。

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
export DATABASE_URL="pgx5://agentmesh:agentmesh@localhost:5432/agentmesh?sslmode=disable"
make migrate-up                         # 应用迁移（启用 vector / uuid-ossp 扩展）
```

对应的 `.env` 片段（密钥仅 env 注入）：

```bash
AGENTMESH_DATABASE_HOST=localhost
AGENTMESH_DATABASE_PORT=5432
AGENTMESH_DATABASE_NAME=agentmesh
AGENTMESH_DATABASE_USER=agentmesh
AGENTMESH_DATABASE_PASSWORD=agentmesh
AGENTMESH_REDIS_URL=redis://localhost:6379/0
```

> 生产环境 `database.sslmode` 须为 `require` / `verify-ca` / `verify-full`，`disable` 在 `app.env=production` 下会被拒绝。迁移与 sqlc 命令详见 [`docs/operations.md`](docs/operations.md#数据库与迁移)。

## 开发

- 分支命名、commit 规范、PR 流程见 [`CONTRIBUTING.md`](CONTRIBUTING.md)
- 设计文档见 [`docs/`](docs/)，技术选型约束与 UX 原则见 [`openspec/project.md`](openspec/project.md)
- 变更提案（change proposals）见 [`openspec/changes/`](openspec/changes/)

## License

待法务确认（见 [`LICENSE`](LICENSE)）。
