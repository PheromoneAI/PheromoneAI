# 运维手册

> pheromoneai 部署与配置参考。进程拆分见 [`openspec/ARCHITECTURE.md`](../openspec/ARCHITECTURE.md)。

## 配置说明

pheromoneai 采用分层配置，优先级从低到高：

```
configs/default.yaml  →  configs/{PHEROMONEAI_ENV}.yaml  →  PHEROMONEAI_* 环境变量  →  --config <path>
```

- **`configs/default.yaml`**：所有字段的安全默认值（仅基础设施级：host、port、连接池、超时），**不含任何密钥**。
- **`configs/{env}.yaml`**：按 `PHEROMONEAI_ENV` 选择的环境覆盖（`development` / `staging` / `production`），合并到 default 之上。
- **`PHEROMONEAI_*` 环境变量**：覆盖任意 YAML 字段。命名规则：`PHEROMONEAI_` 前缀 + 下划线分隔的嵌套路径，如 `PHEROMONEAI_DATABASE_HOST` → `database.host`。
- **`--config <path>`**：CLI flag，优先级最高。指定后**替换** YAML 基底（不再读 `configs/`），但环境变量仍可叠加覆盖。

### 敏感字段来源约束

**密钥类字段（DB 密码、加密主密钥、JWT secret、API Key）禁止写入 YAML**，仅允许从环境变量或 K8s Secret 注入：

- 若 YAML 中检测到 `password` / `secret` / `api_key` / `token` 等敏感 key，启动时写一条 WARN 日志（不阻止启动，留可追溯记录）。
- 各 binary 启动期 fail-fast 校验：缺关键字段直接退出码 2，不监听任何端口。

### 环境变量清单

完整清单见 [`configs/.env.example`](../configs/.env.example)。关键项：

| 环境变量 | 用途 | 必填于 |
|---------|------|--------|
| `PHEROMONEAI_ENV` | 选择环境覆盖文件 | 全部（建议） |
| `PHEROMONEAI_DATABASE_HOST` / `_PORT` / `_NAME` / `_USER` | PG 连接 | 全部 |
| `PHEROMONEAI_DATABASE_PASSWORD` | PG 密码（**仅 env**） | 全部 |
| `PHEROMONEAI_REDIS_URL` | Redis 连接 URL | 全部 |
| `PHEROMONEAI_REDIS_PASSWORD` | Redis 密码（**仅 env**） | Redis 需认证时 |
| `PHEROMONEAI_HTTP_PORT` | HTTP 端口（admin 8080 / gateway 8081） | admin / gateway |
| `PHEROMONEAI_WORKER_CONCURRENCY` | Worker 并发数（>0） | worker |
| `PHEROMONEAI_LOGGING_LEVEL` | 日志级别（debug/info/warn/error） | 全部 |
| `PHEROMONEAI_LOGGING_FORMAT` | 日志格式（json/text） | 全部 |
| `PHEROMONEAI_JWT_SECRET` | JWT HS256 签名密钥（**仅 env**，>= 32 字符） | admin / gateway |
| `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` | AES-256-GCM 主密钥，base64(32 字节)（**仅 env**） | admin / gateway / worker |
| `PHEROMONEAI_GITHUB_OAUTH_CLIENT_ID` / `_SECRET` | GitHub OIDC | admin |

> `PHEROMONEAI_JWT_SECRET` 与 `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` 自 `add-crypto-and-jwt-utilities` 起强制校验：admin / gateway 缺任一即 exit 2；worker 仅需加密密钥（不在 JWT 域）。生产环境（`app.env=production`）额外禁止使用占位符密钥（如 `change-me-in-production`），返回 `weak_crypto_secret`。OIDC 字段由 `add-oidc-github-login` 落地后强制。

> **Agent SK 加密**（`add-agent-credentials`）：v0.1 Agent 的 Secret Key（HMAC 签名密钥）复用同一把 `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` 做 AES-256-GCM 加密落库（与模型 API Key 同域，无独立 `AGENT_SK_ENCRYPTION_KEY`）。这意味着旋转 `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` 需同时迁移模型 API Key 与 Agent SK 密文。生产环境若需分域隔离（SK 旋转不影响模型 Key），可于 v0.2 引入独立 `AGENT_SK_ENCRYPTION_KEY`——`EncryptSK`/`DecryptSK` 已显式接受 `*crypto.Cipher` 参数，切换为独立密钥只需在 admin/gateway 装配处注入不同 Cipher，无业务代码改动。

### 加密与 JWT 密钥生成

两个密钥**必须**从环境变量注入，绝不写入 YAML / 镜像 / 日志。生成命令：

```bash
# AES-256-GCM 主密钥：base64 编码的 32 字节（用于模型 API Key / Agent SK / 分享链接密码加密）
openssl rand -base64 32

# JWT HS256 签名密钥：>= 32 字符的随机串
openssl rand -base64 48
```

K8s 部署通过 `valueFrom.secretKeyRef` 从 Secret 注入。两套密钥刻意分离：泄露其一不影响另一套（JWT secret 泄露只能伪造 token，业务数据密文仍安全；反之亦然）。

| 环境变量 | 生成命令 | 校验规则 |
|---------|---------|---------|
| `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` | `openssl rand -base64 32` | base64 解码后必须 = 32 字节，否则 `bad_encryption_key` |
| `PHEROMONEAI_JWT_SECRET` | `openssl rand -base64 48` | 长度 >= 32 字符，否则 `weak_jwt_secret` |

### GitHub OAuth App 配置

pheromoneai B 端登录用 GitHub OAuth2（admin 是唯一 OIDC consumer）。配置步骤：

1. 在 GitHub 创建 OAuth App：`Settings → Developer settings → OAuth Apps → New OAuth App`。
2. **Authorization callback URL** 必须与 `PHEROMONEAI_AUTH_OIDC_REDIRECT_URL` 完全一致：
   - 生产：`https://pheromoneai.example.com/api/auth/callback`
   - 开发：`http://localhost:8080/api/auth/callback`（GitHub 允许 localhost 具体端口，不支持通配）
3. 拿到 Client ID / Client Secret，通过 env 注入 admin：
   ```
   PHEROMONEAI_AUTH_OIDC_CLIENT_ID=<github client id>
   PHEROMONEAI_AUTH_OIDC_CLIENT_SECRET=<github client secret>
   PHEROMONEAI_AUTH_OIDC_REDIRECT_URL=http://localhost:8080/api/auth/callback
   ```
4. （可选）平台 Admin 首次绑定：把部署者自己的 GitHub user id（数字，可通过 `curl -H "Authorization: token <pat>" https://api.github.com/user` 获取 `.id`）填入：
   ```
   PHEROMONEAI_AUTH_BOOTSTRAP_ADMIN_GITHUB_SUBJECT=<your github numeric id>
   ```
   首次以此账号登录会绑定到 seed 的 `u_admin`（`is_platform_admin=true`）。一旦 `u_admin` 已绑定任何 identity，后续同 subject 登录按普通新用户处理（不重绑），防止 Admin 配置被滥用。

### 登录流程

`GET /api/auth/github/start` → 生成 state 写 `_oidc_state` cookie（HttpOnly/Secure/SameSite=Lax/5min）→ 302 到 GitHub 授权页 → 用户授权 → `GET /api/auth/callback?code=&state=` → 校验 state cookie == query state → 换 token → 调 `/user` → 绑定/创建用户 → 签 JWT（HS256，24h）→ 302 到 `post_login_redirect_url?token=<jwt>`。

| 错误码 | HTTP | 触发条件 |
|--------|:----:|---------|
| `oidc_not_configured` | 500 | admin 启动期缺 OIDC 配置（实际启动期即 exit 2，不会到运行时） |
| `state_mismatch` | 400 | cookie state 与 query state 不一致 |
| `state_expired` | 400 | state cookie 缺失/过期 |
| `oauth_exchange_failed` | 401 | GitHub 拒绝 code 交换 / `/user` 调用失败 |

`GET /api/auth/me`（JWT 保护）返回当前用户 + 已绑 identity 列表；`POST /api/auth/logout` 返回 204（无状态 JWT，前端清 localStorage）。

### RBAC（Team / Agent 双层权限）

admin 的 JWT 保护路由用 `internal/rbac` 中间件做两层权限校验。决策顺序：

| 中间件 | 决策树 | 错误码 |
|--------|--------|--------|
| `RequireTeamRole(roles...)` | 平台 Admin 短路 → 查 team_members.role ∈ roles | `team_role_denied` (403) / `missing_team_id` (400) |
| `RequireAgentRole(roles...)` | 平台 Admin 短路 → Team Owner 短路 → 查 agent_members.role ∈ roles | `agent_role_denied` (403) / `agent_not_found` (404) / `agent_name_ambiguous` (400) |
| `RequirePlatformAdmin()` | 仅 `is_platform_admin=true` | `platform_admin_required` (403) |

- **Team Owner 短路**：Team Owner 无视 Agent 级 RBAC（对 Team 内所有 Agent 有 admin 权限）。
- **Agent name 解析**：`/api/agents/{name}` 的 name 仅 Team 内唯一；URL 带 team 段（`/api/teams/{tid}/agents/{name}`）时按 team 限定，否则跨 Team 命中多条返回 `agent_name_ambiguous`，命中 0 条返回 `agent_not_found`。外部 API（`/api/v1/agents/{id}/...`）用 agent_id 全局唯一。
- **缓存**：LRU 1024 容量 + 30s TTL，缓存 `(team_id,user_id)`/`(agent_id,user_id)`/agent name 解析结果。成员/角色变更后业务 handler 应调 `rbac.InvalidateTeam` / `InvalidateAgent` 主动失效；30s TTL 兜底防止漏调。
- **错误脱敏**：403 响应仅返回错误码（如 `agent_role_denied`），不暴露用户当前角色或期望角色，避免权限结构被推断。
- **归属**：RBAC 仅 admin 用（gateway 外部端点用 Bearer/HMAC/Service Token，与 RBAC 解耦）。

### 各进程启动期必填项

| 进程 | 缺则 exit 2 |
|------|------------|
| admin | `app.name` / `app.env` / `logging.level` / `logging.format` / `http.port` / `database.host` / `database.name` / `database.user` / `redis.url` / `jwt.secret` / `crypto.encryption_key` / `auth.oidc.client_id` / `auth.oidc.client_secret` / `auth.oidc.redirect_url` |
| gateway | 同 admin（`jwt.secret` + `crypto.encryption_key`） |
| worker | `app.name` / `app.env` / `logging.*` / `worker.concurrency` / `database.*` / `redis.url` / `crypto.encryption_key`（无需 `jwt.secret`，不在 JWT 域） |
| cronjobs | `app.name` / `app.env` / `logging.*` / `database.*` / `redis.url`（无需 crypto 密钥） |

> DB / Redis 为全部进程必填：admin/gateway/worker 读写 PG，cronjobs 跑清理任务也依赖 PG/Redis。生产环境（`app.env=production`）禁止 `database.sslmode=disable`，否则返回 `ssl_required_in_production`。

### LLM Provider 与模型管理

Team Admin 在 `team_models` 表配置模型池：每个模型记录 provider、model_name、API Key（AES-256-GCM 加密存储）及默认参数。Worker 执行 run 时经 `model.LoadModel(team_model_id)` 解密密钥 + 实例化 Provider（带 60s LRU 缓存）。

**内置 Provider**（`internal/model/providers`，启动期 `RegisterAllBuiltinProviders()` 显式注册）：

| Provider key | 默认 BaseURL（可被 `api_base_url` 覆盖） | 说明 |
|------|------|------|
| `anthropic` | `https://api.anthropic.com` | Claude 系列，支持 thinking 模式 |
| `openai` | （SDK 默认） | OpenAI / Azure OpenAI / OpenAI 兼容代理 |
| `qwen` | `https://dashscope.aliyuncs.com/compatible-mode/v1` | 通义千问，复用 OpenAI 兼容协议 |

> v0.1 Provider 实现为 stub（满足 `model.LLMProvider` 接口，`Chat`/`ChatStream` 返回 `ErrNotImplemented`）；Phase 6（`add-worker-with-eino`）替换为 eino 适配，届时同时满足 eino `model.BaseChatModel`，可直接喂 `adk.ChatModelAgentConfig.Model`。

**加密密钥**：模型 API Key 复用单一 `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY`（见上「加密与 JWT 密钥生成」），不另设 `MODEL_ENCRYPTION_KEY`。密钥旋转需 SQL 脚本批量解密 + 重新加密所有 `team_models.api_key_encrypted`（v0.2 可演进到 Envelope Encryption，`EncryptAPIKey`/`DecryptAPIKey` 接口不变）。

**API Key 暴露面**：列表/详情 API 仅返回 `api_key_preview`（前 3 + `…` + 后 4，≤7 字符全 `*`）；日志/metric/trace/错误响应均不写密钥片段或长度。审计日志 `model_changed` 的 `fields_changed` 不含 `api_key`/`api_key_encrypted`，密钥轮换记为 `action=rotate_key`。

## 数据库与迁移

### PostgreSQL（16 + pgvector）

- **驱动**：`jackc/pgx/v5`（原生 binary 协议，不走 `database/sql` 桥接）。
- **连接池**：`internal/store/pg.Client`，默认 `max_conns=25` / `min_conns=2` / `max_conn_lifetime=1h` / `max_conn_idle_time=30m` / `health_check_period=1m`，均可在 `database.*` 配置覆盖。
- **statement_timeout**：每个连接建立时通过 `RuntimeParams` 注入 `statement_timeout=30s`（默认），避免长事务拖垮 DB。业务 LLM 调用不走 PG，30s 是安全上限。
- **启动校验**：`pg.Open` 内部 `Ping` 一次验证可达，并执行 `SELECT extname FROM pg_extension WHERE extname='vector'` 校验 pgvector 已安装；缺失则返回 `pgvector extension not installed` 并引导跑 `make migrate-up`。校验失败进程 exit 1。

### Redis（7+）

- **客户端**：`redis/go-redis/v9`，`internal/store/redis.Client`。
- **URL**：支持 `redis://` / `rediss://`（TLS）/ `redis-sentinel://`，认证与 DB 索引由 URL 承载；`redis.password` 仅作 env-only 覆盖（用于 secret 与 URL 分离注入的场景）。
- **连接池**：`pool_size=0` 表示按 `10*GOMAXPROCS` 自动推导；`min_idle_conns=2` / `dial_timeout=5s` / `read_timeout=3s` / `write_timeout=3s`。
- **启动校验**：`Open` 内 `Ping` 后取 `INFO server` 的 `redis_version`，低于 7.0 返回 `redis version >=7.0 required`（StreamBridge 依赖 7.0+ Streams 持久化优化）。

### 迁移工具（golang-migrate v4）

迁移文件位于 `migrations/`，命名约定 `{NNNN}_{description}.up.sql` / `{NNNN}_{description}.down.sql`（4 位递增序号，每个迁移聚焦一个主题，必须同时有 up + down）。`0001_init` 启用 `vector` + `uuid-ossp` 扩展。

Makefile 命令（`DATABASE_URL` 须为 `pgx5://` URL，migrate CLI 以 `pgx5` tag 编译以匹配 pgx/v5 驱动）：

```bash
export DATABASE_URL="pgx5://pheromoneai:secret@localhost:5432/pheromoneai?sslmode=disable"

make migrate-up        # 应用所有待执行迁移
make migrate-down      # 回滚最近一个迁移
make migrate-version   # 查看当前版本
make migrate-create name=add_foo   # 新建一对迁移文件
make migrate-force v=1 # 强制设定版本（修复脏状态）
```

### 业务表（迁移 0002+）

每个 schema proposal 落一对迁移文件（`{NNNN}_{topic}.up/down.sql`），4 位递增序号、必须成对可逆。已落地的表：

| 迁移 | 表 | 用途 |
|------|----|------|
| `0002_identity_and_org` | `users` | B 端平台用户主身份，主键 `user_id`（内部稳定标识，所有业务表 FK 指向它） |
| | `user_identities` | B 端多登录方式绑定到同一 `user_id`；`UNIQUE(provider, subject)` 防跨用户重复绑定，删用户级联删除 |
| | `user_mappings` | **C 端**终端用户跨渠道身份统一，主键 `uid`；与 B 端 `user_identities` 严格隔离，无 FK 到 `users` |
| | `teams` | 组织容器，`created_by` 仅审计不加 FK（允许 dangling），`deleted_at` 软删除 |
| | `team_members` | 用户↔Team 成员关系，复合主键 `(team_id, user_id)`，`role` CHECK `owner/admin/member` |
| | `agent_members` | Agent 级 RBAC，`role` CHECK `admin/write/read`；`agent_id` 外键延后到 `add-schema-agents` 通过 `ALTER` 补 |
| `0003_seed_platform_admin` | （`users` 种子） | 预置 `u_admin`（`is_platform_admin=TRUE`），不绑 identity，等待首次 GitHub OIDC 登录补绑 |
| `0004_agents` | `agents` | Agent 主体，`team_id` FK 到 `teams`；`model_name` 暂无 FK（待 `add-model-management` ALTER 补）；`status`/`visibility`/`reasoning_effort` CHECK；软删除 `deleted_at` |
| | `agent_api_tokens` | Bearer Token + AK/SK 凭证；明文不入库（bearer 存 `token_hash`、aksk 存 `access_key`+`secret_key_encrypted`）；`token_type` CHECK `bearer/aksk`；删 Agent 级联 |
| | `skills_registry` | 全局 Skill Hub 注册表，`name` UNIQUE；`skill_source` CHECK `builtin/custom/organization`；记录存储 URL + SHA-256 |
| | `mcp_servers` | 全局 MCP Hub 注册表，`name` UNIQUE；`transport_type` CHECK `stdio/sse/streamable_http` |
| | `agent_skills` | Agent↔Skill 多对多，复合主键 `(agent_id, skill_id)`，`load_strategy` CHECK `on_demand/preload`；双向 CASCADE |
| | `agent_mcp_servers` | Agent↔MCP 多对多，复合主键 `(agent_id, mcp_server_id)`，`override_config` 覆盖；双向 CASCADE |
| | `agent_memories` | 统一 context + fact 记忆，`embedding VECTOR(1536)`（OpenAI text-embedding-3-small 维度）；`UNIQUE(uid, agent_id, memory_type, content_md5)`；删 Agent 级联 |
| | `agent_quotas` | 每 Agent 一行配额配置，PK = `agent_id`（外键 CASCADE）；`total_tokens_window` CHECK `day/week/month` |
| | `agent_channels` | **v0.2 IM 渠道占位**，v0.1 不写入业务数据（应用层不读不写）；表结构对齐 D8 §8.3.6，`UNIQUE(agent_id, channel_type)` |
| | （`agent_members` ALTER） | 补齐 `agent_members.agent_id` → `agents.agent_id` 的延后 FK（`fk_agent_members_agent`，ON DELETE CASCADE） |
| `0005_runs_and_runtime` | `runs` | 执行记录 + Worker 任务队列（同一张表）；`status` CHECK `pending/running/success/failed/cancelled/timeout/interrupted`（`interrupted`=HITL 等待或取消保留 checkpoint）；`source` CHECK `web/api/feishu/dingtalk/wecom/a2a/eval/sandbox/kafka`；含 A2A（`caller_agent_id`/`caller_run_id`/`a2a_session_id`/`a2a_wait_mode`）+ Token 计量（`input_tokens`/`output_tokens`/`total_tokens`/`duration_ms`）字段；`assistant_id` **无 FK**（Agent 软删/物理清理时不级联删 runs 历史，保留运营审计） |
| | `threads_meta` | thread 元数据，`thread_type` CHECK `user/a2a_session/channel/eval/sandbox`（`eval-`/`sandbox-` 前缀隔离）；`assistant_id` 无 FK（同 runs 审计保留理由） |
| | `run_events` | 事件审计与历史回看（实时事件走 Redis Stream，run 完成后 Worker 落盘再 trim Stream）；`event_type` CHECK `token/thinking/tool_call/tool_result/error/end/interrupt/resume/quota_warn`；`run_id` **无 FK**（事件保留期长于 runs，生命周期由业务管） |
| | `feedback` | 用户对 run 输出的评价；`rating` SMALLINT 可空，非空时 `BETWEEN 1 AND 5`（1-5 整数语义，非 -1/0/1） |
| | `run_approvals` | HITL 工具调用审批记录；`status` CHECK `pending/approved/rejected/modified`；pending 审批将 run 钉在 `interrupted` 状态 |
| | `thread_data` | thread 工作区文件清单（实际文件在 PV/对象存储，此表只记 manifest 供 UI 列举与清理） |
| | `company_config` | 实例级运行时配置（key → JSONB value）；种子 5 项默认值：`default_model`(null，待 model-management 回填) / `max_concurrent_subagents`(3) / `memory_retention_days`(90) / `session_idle_timeout_hours`(24) / `agent_delete_retention_days`(30) |
| `0006_eval_and_channels` | `eval_templates` | 评估模板库（`source` CHECK `builtin/user/organization`）；`scenario_json` 是完整场景定义（steps+var_sets+assertions 内嵌 JSONB，不拆表）；builtin 模板由 0007 种子；软删除 `deleted_at` |
| | `eval_scenarios` | 绑定单个 Agent 的具体场景；`agent_id` FK CASCADE 到 `agents`；`template_id` **无 FK**（模板可独立删除，场景已自包含快照）；`steps_json`/`var_sets` JSONB 内嵌测试用例/步骤/断言（整体替换语义） |
| | `eval_runs` | 一次评估运行：场景+Agent 配置快照 + 聚合统计；`scenario_id`+`agent_id` 双 FK CASCADE；`status` CHECK `pending/running/completed/failed/cancelled`；`production_run_ids` 列出执行测试用例的真实 run |
| | `eval_run_results` | 每个测试用例一行；`eval_run_id` FK CASCADE；UNIQUE`(eval_run_id, test_index)`；`status` CHECK `pending/running/passed/failed/error`；`thread_id` 指向执行该用例的真实 run（eval thread） |
| | `eval_step_results` | 每个步骤一行；`result_id` FK CASCADE；UNIQUE`(result_id, step_order)`；`assertion_results`/`llm_judge_scores` JSONB 存断言与法官评分；`status` CHECK 5 值 |
| | `eval_share_links` | 无登录分享链接；`share_token` 直接做 PK（URL-safe 随机串，仅按 token 查）；`eval_run_id` FK CASCADE；`expires_at` 必填；可选密码保护（`password_hash` bcrypt） |
| | `platform_channels` | **v0.2 IM 渠道凭证占位**，v0.1 不读不写；`channel_type` PK；`credential_json` 在 v0.2 实现 IM 时补 AES-256-GCM 加密层 |
| | `channel_routes` | **v0.2 每 Agent 渠道路由占位**；`agent_id` FK CASCADE、`channel_type` FK 到 `platform_channels`；UNIQUE`(channel_type, route_key)`；v0.1 不读不写 |
| `0007_seed_eval_templates` | （`eval_templates` 种子） | 预置 3 个 builtin 模板：`tpl-builtin-happy-path`（内容改写全流程）/ `tpl-builtin-boundary`（边界拒绝测试）/ `tpl-builtin-retry`（敏感词自动重试）；每条 `scenario_json` 含合法 steps 数组（含 assertions）；`ON CONFLICT DO NOTHING` 幂等 |
| `0008_team_models` | `team_models` | Team 级 LLM 模型池，`team_id` FK CASCADE；`api_key_encrypted` 存 AES-256-GCM 密文（明文永不入库）；`default_max_tokens`/`default_temperature`/`default_top_p` 带 CHECK 兜底；`(team_id,name)` UNIQUE；物理删除（无软删，模型数量少且人类标签可辨） |
| | （`agents` ALTER） | 补齐 `agents.model_name` → `team_models.id` 的延后 FK（`fk_agents_model`，ON DELETE SET NULL：删模型置空 Agent 的 model_name，留给 owner 重配，而非级联删 Agent） |

> **与 hermes-agent 的差异**：pheromoneai 是全新项目，runtime 表走 **完整 DDL**（对齐 D8 §8.4 全字段，含 A2A 扩展与 Token 计量），不是 hermes-agent 那套"增量 ALTER"补丁路径。`runs.assistant_id`、`run_events.run_id`、`feedback.run_id`、`run_approvals.run_id` 均 **不加 FK**——run 历史与事件审计的保留期长于 Agent / run 本体，物理清理由 CronJob 按保留策略单独执行（详见 cronjobs proposal），FK 会阻塞删除或误级联。`checkpoints` 表 **不在本迁移创建**：eino 框架的 CheckPointStore 在 worker 启动时自管理表 schema，pheromoneai 迁移不越界（避免与 eino 内部协议冲突）。评估子系统（0006）测试用例/步骤/断言用 JSONB 内嵌在 `eval_scenarios.steps_json`/`var_sets`，**不拆独立表**（整体替换编辑语义，查询路径只有"按场景拉全部"）；`eval_scenarios.template_id` **无 FK**（模板可独立删除，场景已自包含快照）；`eval_share_links.share_token` 直接做 PK（仅按 token 查，省一个索引）。

> **B/C 端隔离**：`users` + `user_identities` 服务 B 端（Web 后台运营/开发，JWT 认 `user_id`）；`user_mappings` 服务 C 端（IM 渠道终端用户，业务认 `uid`）。两套不互通。

#### agent_memories 的 HNSW 向量索引创建时机

`0004_agents` **不创建** HNSW 索引：fact 记忆数据量 < 10K 时暴力扫描（顺序扫描 + `<=>`）比 HNSW 更快，且建索引在数据量大时是 O(N log N) 的重操作。运维需监控 `SELECT COUNT(*) FROM agent_memories WHERE memory_type='fact'`，**达到 10K 时手动创建**（用 `CONCURRENTLY` 避免锁表）：

```sql
CREATE INDEX CONCURRENTLY ix_am_embedding ON agent_memories
USING hnsw (embedding vector_cosine_ops)
WHERE memory_type = 'fact';
```

> `agent_channels` 为 v0.2 IM 渠道预留表，v0.1 应用层不读不写，仅允许手工插行调试，减少 v0.2 迁移成本。

### SQL 代码生成（sqlc v1.27+）

- 配置：`sqlc.yaml`（engine `postgresql`，schema 指向 `migrations/`，queries 指向 `internal/store/pg/queries/`，生成到 `internal/store/pg/gen/`）。
- 写 SQL 后跑 `make sqlc-generate` 生成类型安全查询代码；生成文件顶部含 `// Code generated by sqlc. DO NOT EDIT.`，禁止手改。
- pgvector 类型已注册：`vector` 列映射到 `github.com/pgvector/pgvector-go.Vector`。

### 最小权限要求

| 资源 | 权限 |
|------|------|
| PG 应用账号 | `CONNECT` on database；`USAGE` on schema；目标表的 `SELECT/INSERT/UPDATE/DELETE` |
| PG 迁移账号 | `CREATEDB` 或对目标库 `CREATE` + 扩展安装权限（`CREATE EXTENSION` 需 superuser 或预装） |
| Redis | 无 ACL 时全权限；生产建议用 ACL 限制为 `+@all -@dangerous` |

> pgvector 扩展通常由 DBA 预装（`CREATE EXTENSION vector` 需 superuser）。应用账号只需能 `SELECT pg_extension` 验证存在性。

## 日志

- **格式**：JSON，输出到 stdout（K8s 侧 Promtail 采集到 Loki）。
- **固定字段**：`time` / `level` / `msg` / `service` / `version`，外加业务上下文。
- **trace**：`trace_id` / `span_id` 从 context 提取（v0.1 手动注入，后续接 OTel）。
- **脱敏**：所有 key 名含 `password` / `secret` / `api_key` / `apikey` / `token` / `access_key` / `refresh_token`（不区分大小写，子串匹配）的日志属性，值自动替换为 `***redacted***`，包括 `slog.Group` 内嵌字段。

示例：

```json
{"time":"2026-06-28T10:30:00.123Z","level":"INFO","msg":"run started","run_id":"abc","agent_id":"xyz","service":"pheromoneai-gateway","version":"v0.1.0"}
```

启动 banner（每个 binary 启动后第一条 INFO）：

```json
{"level":"INFO","msg":"starting","commit":"abc1234","env":"production","pid":12345,"service":"pheromoneai-gateway","version":"v0.1.0"}
```

## HTTP 服务器

admin 与 gateway 共用 `internal/httpserver` 装配模板（Gin v1.10+），worker 用 `net/http.ServeMux` 轻量探针（不引 Gin），cronjobs 无 HTTP。三者复用同一份 `internal/health` 就绪检查逻辑。

### 端口分配与公开/内网定位

| 进程 | 默认端口 | 端点 | 公开/内网 | 框架 |
|------|:------:|------|:--------:|------|
| `admin` | `:8080` | `/api/*`（JWT）+ `/share/*` + `/health` `/ready` `/metrics` | 内网（Ingress `pheromoneai.example.com`，可仅内网） | Gin |
| `gateway` | `:8081` | `/api/v1/*` + `/a2a/*` + `/share/*` + `/.well-known/*` + 探针 | 对外（Ingress `api.pheromoneai.example.com`） | Gin |
| `worker` | `:8090` | `/health` `/ready` `/metrics` | 内网（仅 metrics 抓取 + 探针） | net/http |
| `cronjobs` | — | 无 HTTP | — | — |

> 三者 SHALL NOT 共享端口；K8s Service 各自独立暴露。`/metrics` 不加密、不鉴权（业界惯例直拉），靠 NetworkPolicy / Service 限制仅 Prometheus 抓取。

### HTTP 配置（`http.admin` / `http.gateway` 子段）

admin 与 gateway 各自一份 `HTTPInstanceConfig`，互不污染：

```yaml
http:
  admin:
    addr: ":8080"
    read_timeout: 30s        # 慢客户端防拖垮
    write_timeout: 30s       # SSE 端点由 handler 自管 ctx 绕开
    idle_timeout: 120s       # keep-alive
    shutdown_timeout: 30s    # graceful 等待上限
    max_header_bytes: 1048576   # 1MB
    max_body_bytes: 10485760    # 10MB（IM 文件上传走独立路径）
    trusted_proxies: ["10.0.0.0/8"]   # X-Forwarded-For 解析来源
    cors:
      allowed_origins: ["https://pheromoneai.example.com"]
      allowed_methods: [GET, POST, PUT, PATCH, DELETE, OPTIONS]
      allowed_headers: [Authorization, Content-Type, X-Request-Id, traceparent]
      expose_headers: [X-Request-Id]
      max_age: 600
  gateway: { ... 同构 ... }
```

worker 探针端口在 `worker.probe_addr`（默认 `:8090`）。

### 超时与 SSE 联动

`http.Server` 显式设置 `ReadTimeout` / `WriteTimeout` / `IdleTimeout` / `MaxHeaderBytes`，**不使用零值默认**（零值无超时会被慢客户端打满）。**SSE 端点**（`/runs/stream`、`/threads/:tid/runs/:rid/join`）是长连接，必须绕开 `WriteTimeout`——由各自 handler 自行管理 `ctx` 超时，不依赖 server 级 WriteTimeout 切断。

### CORS 注意事项

- **生产 SHALL NOT 含 `*`**：`config.Validate` 强制，违反返回 `cors_wildcard_in_production`，启动失败（exit 2）。dev / staging 允许 `*` 便于多端口联调。
- admin 与 gateway **各自独立 AllowedOrigins**：admin 通常仅 Web 域，gateway 可能允许更广泛的外部域，跨实例不互相污染。
- 未在白名单的 Origin：响应**不附** CORS 头，浏览器侧自然拦截，且**不返回 4xx**（保持端点存在性隐蔽）。
- 配合 `Access-Control-Allow-Credentials: true` 时，`*` 不能字面返回——中间件回显请求方 Origin。

### CORS 与 SSE 联动

SSE（`EventSource`）受同源策略约束，浏览器对 SSE 的 CORS 预检行为与 XHR 略有差异：

- `EventSource` **不支持自定义 header**，因此鉴权 token 须走 cookie（`withCredentials`）或 query 参数，不能放 `Authorization` 头。
- 若 SSE 走 cookie 鉴权，CORS 必须配 `Access-Control-Allow-Credentials: true` + 具体 Origin（非 `*`），否则浏览器拒绝带 cookie 的跨域 SSE。
- `Access-Control-Expose-Headers` 须包含 SSE 自定义响应头（如 `X-Request-Id`、`Last-Event-ID`），否则前端读不到。
- gateway 的外部 SSE（`/api/v1/agents/:id/runs/stream`）面向 Bearer token 客户端（非浏览器 EventSource），CORS 通常不适用；admin 的沙盒 SSE（`/api/agents/:name/sandbox/runs/stream`）面向 Web，需严格 CORS。

### 中间件链顺序（admin / gateway 共用）

```
请求 →
  1. RequestID     （最早注入，所有日志/错误响应都带 request_id + trace_id）
  2. Logging       （记录 started/completed 两条；preflight 也记日志便于排查 CORS）
  3. Metrics       （http_requests_total / http_request_duration_seconds，path 用 route template）
  4. CORS          （preflight OPTIONS 提前拦截）
  5. Recover       （兜底所有 panic → 500，不暴露详情；在 Logging 之后便于记录 panic）
  6. BodyLimit     （MaxBytesReader，超限 413）
  → 通用路由 /health /ready /metrics
  → 业务路由（MountFunc 注入，各自鉴权中间件 JWT/RBAC 或 Bearer/HMAC）
```

**关键**：Recover 在 Logging 之后，便于日志记录 panic；CORS 在 Logging 之后，preflight 也产生日志；path label 用 route template（`/api/agents/:name`）而非原始 URI，避免 cardinality 爆炸；不存在的路由 path 标记为 `not_found`。

### 健康检查双探针

| 端点 | 用途 | 检查内容 | 失败行为 |
|------|------|---------|---------|
| `/health` | Liveness（K8s 判断是否重启） | 仅返回 200 `{"status":"ok"}`，不查依赖 | 永不失败 |
| `/ready` | Readiness（K8s 判断是否接流量） | 并发 ping PG + Redis，3s 内返回 | 任一不可达 → 503 `{"status":"not_ready",...}` |

理由：依赖暂时不可达不应触发重启（restart 也救不了），而是不接流量、等恢复。三个进程（admin/gateway/worker）共用同一份 `internal/health.Check` 逻辑。

### Graceful Shutdown

收到 SIGTERM / SIGINT → `bootstrap.SignalContext` 取消主 ctx → `http.Server.Shutdown(timeoutCtx)` 停止接收新请求、等待现有请求完成（最长 `shutdown_timeout`，默认 30s）→ 超时则 `http.Server.Close()` 强制断开并写 WARN 日志。PG/Redis 连接由 `bootstrap.Stores.Shutdown` 反序关闭（Redis 先、PG 后）。

### TrustedProxies

Gin 默认信任所有 proxy 的 `X-Forwarded-For`，可被伪造客户端 IP。**SHALL 显式配置** `trusted_proxies` 为 K8s 节点 CIDR / Ingress 内网 IP；默认值仅 `["["127.0.0.1"]"]`（本地回环），生产部署必须显式配置内网网段（如 `["10.0.0.0/8"]`）。

## CI/CD 流水线

CI/CD 基于 GitHub Actions，定义在 `.github/workflows/`。详见 openspec change `bootstrap-ci-pipeline`。

### CI（`.github/workflows/ci.yml`）

触发：`pull_request`（任意分支）+ `push` 到 `main`。同分支新推送自动取消旧运行（`concurrency.cancel-in-progress`）。五个 job 并行：

| Job | 内容 | 阻塞 PR |
|-----|------|:------:|
| `go-quality` | `go vet` + `make lint`（golangci-lint v2）+ `make test`（`-race -coverprofile`）；coverage 以 `coverage.out` / `coverage.html` artifact 上传 | ✅ |
| `go-security` | `gosec`（SARIF）+ `govulncheck`；结果上传到 GitHub Security tab | ✅ |
| `web-quality` | `pnpm typecheck` + `pnpm lint` + `pnpm build` + `pnpm test`；`web/dist` 作为 artifact 上传 | ✅ |
| `migration-test` | testcontainers 起 pgvector PG，跑 `migrations` 集成测试验证 up→down 可逆 | ⚠️ PR 上 `continue-on-error`（仅警告，不阻塞）；main 上阻塞 |
| `integration-test` | `go test -tags=integration -timeout=15m ./test/...`（testcontainers PG + Redis） | 仅 main/tag 触发 |

> `migration-test` 与 `integration-test` 用 testcontainers 自启容器（依赖 runner 的 Docker 引擎），**不**在 workflow 里配 `services:` 容器，避免双重容器与 pgvector 镜像冲突。

### Release（`.github/workflows/release.yml`）

触发：推送 `v*` tag。matrix 并行构建 **4 个镜像**（`admin` / `gateway` / `worker` / `cronjobs`），各自用 `Dockerfile.<service>` 多阶段构建：

- builder：`golang:1.26-alpine`，`CGO_ENABLED=0` 静态编译，`-ldflags` 注入 `pkg/version.{Version,Commit,BuildTime}`（与 Makefile 一致）。
- runtime：`gcr.io/distroless/static-debian12:nonroot`（CA 证书 + tzdata，无 shell，nonroot）。admin 镜像额外含 `web/dist`（node 阶段构建）。
- 平台：`linux/amd64`（v0.1 不需 arm64）。

镜像 tag（`docker/metadata-action`，以 `v0.1.0` 为例）：

```
<registry>/pheromoneai-<service>:v0.1.0
<registry>/pheromoneai-<service>:0.1.0
<registry>/pheromoneai-<service>:0.1
<registry>/pheromoneai-<service>:0
<registry>/pheromoneai-<service>:sha-abc1234
```

**不打 `:latest`**——明确 tag 才能 rollback 到精确版本（避免 K8s 滚动更新混乱）。

每个镜像构建后跑 `aquasecurity/trivy-action`：`CRITICAL` / `HIGH` 漏洞（`ignore-unfixed`）使 job 失败，SARIF 上传到 Security tab。

推送 registry 通过 repo secrets 配置：`REGISTRY`（vars）/ `REGISTRY_USERNAME` / `REGISTRY_PASSWORD`。

### 本地复现 CI

```bash
make ci-local
```

不依赖 `act`，直接跑 `go vet` + `make lint` + `make test` + web 全套 + migration up→down→up（用 `docker compose` 起 PG）。镜像构建用：

```bash
docker build -f Dockerfile.gateway --build-arg VERSION=$(git describe --tags) \
  --build-arg COMMIT=$(git rev-parse --short HEAD) -t pheromoneai-gateway .
```

### 依赖更新（Dependabot）

`.github/dependabot.yml` 配置 4 个 ecosystem：

| ecosystem | directory | 频率 |
|-----------|-----------|------|
| `gomod` | `/` | weekly |
| `npm` | `/web` | weekly |
| `github-actions` | `/` | monthly |
| `docker` | `/` | monthly |

所有 dependabot PR 自动加 `dependencies` 标签，**不自动合并**，由 maintainer 审。Actions 用稳定主版本号（`@vN`），dependabot 跟进升级。

### PR 规范

- `.github/pull_request_template.md`：变更描述 / 关联 OpenSpec change-id / 测试方式 / 风险评估 / 检查清单。
- `.github/CODEOWNERS`：`migrations/` 需 DB reviewer、`configs/` 需 ops reviewer、`openspec/` 需 architect reviewer、`.github/` 与 `Dockerfile.*` 需 maintainer + ops。



## 对象存储（S3 / MinIO）

pheromoneai 用 S3 兼容对象存储保存 Skill 的 `SKILL.md` 内容（`skills_registry.storage_url` 指向 `s3://{bucket}/{skill_id}/SKILL.md`）。生产用 AWS S3 或自建 MinIO；开发用同集群 MinIO。

### 配置

| 配置项 | env | 说明 |
|--------|-----|------|
| `object_store.endpoint` | `PHEROMONEAI_OBJECT_STORE_ENDPOINT` | `minio:9000` 或 `s3.amazonaws.com`（host[:port]） |
| `object_store.access_key` | `PHEROMONEAI_OBJECT_STORE_ACCESS_KEY` | env-only |
| `object_store.secret_key` | `PHEROMONEAI_OBJECT_STORE_SECRET_KEY` | env-only |
| `object_store.bucket` | `PHEROMONEAI_OBJECT_STORE_BUCKET` | 默认 `pheromoneai-skills` |
| `object_store.region` | `PHEROMONEAI_OBJECT_STORE_REGION` | 默认 `us-east-1` |
| `object_store.use_ssl` | `PHEROMONEAI_OBJECT_STORE_USE_SSL` | 生产 `true` |
| `object_store.auto_create` | `PHEROMONEAI_OBJECT_STORE_AUTO_CREATE` | dev `true`（bucket 缺失自动建）；prod `false`（缺失则 exit 2） |

admin（上传 SKILL.md）与 worker（LoadCapabilities 拉取）均要求配置对象存储，启动校验缺失则 exit 2（见 `config.requireObjectStore`）。

### Bucket 命名与 IAM 最小权限

- Bucket：`pheromoneai-skills`（全局唯一，跨 Team 共享；Skill 通过 `skill_source` 区分 builtin/organization）。
- IAM 策略仅授予该 bucket 的 `s3:PutObject` / `s3:GetObject` / `s3:DeleteObject`，**不授予** `s3:DeleteBucket` / `s3:ListAllMyBuckets`：

```json
{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
    "Resource": ["arn:aws:s3:::pheromoneai-skills/*"]
  }]
}
```

- 生产 `auto_create=false`：bucket 必须由 IaC 预创建，进程启动只校验存在性，不自动建桶（避免误建跨账号 bucket）。

### 启动校验

`internal/storage.NewMinIOStore` 启动期 `BucketExists` 校验：缺失且 `auto_create=true` → `MakeBucket`；缺失且 `auto_create=false` → 返回 `ErrBucketMissing` → `bootstrap.OpenObjectStore` exit 2。

## Redis 容量评估（StreamBridge）

StreamBridge 用 Redis Stream 持久化每个 run 的事件流，`MAXLEN ~ 5000` + `EXPIRE 1h`。容量估算：

| 组件 | 单 run | 100 并发 run |
|------|--------|--------------|
| Stream MAXLEN 5000 × 平均 100 字节/事件 | ~500 KB | ~50 MB |
| Worker EventBatcher 缓冲（1000 × 200 字节） | ~200 KB | ~20 MB（Worker 进程内存，非 Redis） |
| `run:{id}:status` 键 | ~20 字节 | ~2 KB |

- **Redis 内存预算**：1 GB 实例可承载 100+ 并发 run，Stream 占用 < 50 MB，余量充足。
- **TTL 自动回收**：每个 stream key 每次 XADD 续期 1h；run 结束后 1h 自动过期，无需手动清理。
- **MAXLEN 近似裁剪**：用 `~ 5000`（非精确），Redis 按节点裁剪，比精确 `MAXLEN` 快；允许略多于 5000 条，可接受。
- **Pub/Sub 不占内存**：`notify`/`cancel` 频道是 fire-and-forget，无订阅者时消息直接丢弃（靠 XREAD 兜底，见 design 6.10.2）。
- **指标基数**：5 个 Prometheus 指标，标签仅 `event_type`（≤7 值），无 `run_id`/`agent_id`（高基数会爆 Prometheus）。

**容量告警**（Phase 10 monitoring 定义规则）：`streambridge_redis_disconnected_seconds_total` 5 分钟内增长 > 60 → P1（Redis 长时间不可达）。

## Worker 进程（eino 执行引擎）

Worker 是 4 进程拆分里的执行引擎：无业务 HTTP，仅 `:8090` 的 `/health` `/ready` `/metrics` 探针。它轮询 `runs` 表抢 pending 任务，用 eino adk 跑 Agent，事件经 StreamBridge 推给 Gateway SSE 客户端。

### 启动依赖

Worker 启动必须满足（缺一即 exit 非 0）：

| 依赖 | 来源 | 用途 |
|------|------|------|
| `PHEROMONEAI_DATABASE_*` | env / K8s Secret | runs 表抢任务 + run_events 落库 + checkpoints |
| `PHEROMONEAI_REDIS_URL` | env / K8s Secret | StreamBridge Publisher/Subscriber（事件 + cancel） |
| `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` | env / K8s Secret | 解密 model API key（复用单一主密钥） |
| `PHEROMONEAI_OBJECT_STORE_*` | env / K8s Secret | 拉取 SKILL.md 内容（LoadCapabilities） |
| `HOSTNAME` | K8s Pod 名 | Worker ID（进程级唯一，盖在 runs.worker_id） |

### 配置（`worker:` 段）

```yaml
worker:
  concurrency: 50                    # 并发 run 数（buffered-channel 信号量）
  heartbeat_interval_seconds: 5      # 心跳刷新 cadence
  shutdown_timeout_seconds: 30       # graceful shutdown 等在途 run 的上限
  fetch_idle_sleep_ms: 200           # 无任务时空轮询退避
  probe_addr: ":8090"                # /health /ready /metrics 监听
```

- `concurrency` 决定信号量容量；超出的 pending run 等槽位释放。50 适配 4 副本 × 25 PG 连接。
- `fetch_idle_sleep_ms` 是 idle 轮询退避；200ms 平衡响应与 PG QPS。未来可接 LISTEN/NOTIFY 实时唤醒（本版本不实现）。
- `heartbeat_interval_seconds` 配合 cronjob 心跳巡检（Phase 10）：running run 心跳超时 → 重置为 pending/failed。

### 抢任务机制（Advisory Lock + SKIP LOCKED）

单条 SQL 原子抢任务 + thread 级互斥（`internal/store/pg/queries/runs_worker.sql` 的 `FetchAndLock`）：

- `WITH next_task AS (SELECT run_id FROM runs WHERE status='pending' AND NOT EXISTS(...同 thread 已 running...) ORDER BY priority DESC, created_at LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE runs SET status='running', worker_id=$1, ...`
- `SKIP LOCKED` 让多 Worker 副本并发各抢一行不阻塞；`NOT EXISTS` 子查询实现同 thread 串行（一个 thread 同时只有一个 run 在跑）。
- 无任务 → `pgx.ErrNoRows` → store 包装为 `worker.ErrNoTask` → pool sleep `fetch_idle_sleep_ms` 重试。

终态写 `UpdateRunStatus` 带 `WHERE status='running'` 防覆盖：cancel/timeout 已把 run 翻走时，UPDATE 影响 0 行（非错误）。

### 执行流程（Runner.Execute）

```
FetchAndLock 抢到 run
  → GetAgentByID 加载 Agent
  → status 校验（非 published 拒绝；metadata_json.sandbox=true 例外）
  → LoadEinoModel（解密 API key + eino-ext 造 ChatModel，LRU 256/60s 缓存）
  → LoadCapabilities（tool_groups + skills + MCP，LRU 1024/60s）
  → adk.NewChatModelAgent（SOUL 作 system prompt + ModelRetryConfig 5xx 退避 3 次）
  → SubscribeCancel 监听 run:{id}:cancel（收到 → cancel 本地 ctx）
  → adk.NewRunner（CheckPointStore=PG，EnableStreaming=true）
  → runner.Run(messages, WithCheckPointID(thread_id))
  → 消费 AsyncIterator[*AgentEvent] → 转 StreamEvent → Publish（token/thinking/tool_call/tool_result/interrupt/error + seq）
  → UpdateRunStatus(success/failed/cancelled) + PublishEnd + BatchInsertRunEvents
```

- **模型重试**：eino `ModelRetryConfig`（MaxRetries=3，退避 500ms/1s/2s，4xx 不重试）——不手写 wrapper。
- **fallback**：暂未接（agents 表无 `fallback_model_name` 列，spec 9.2 笔误；待该列落地接 eino `ModelFailoverConfig`）。
- **Tool 错误不 fail run**：eino ReAct 默认把 tool 错误包成 tool_result(is_error=true) 回喂 LLM。
- **cancel**：收到 `run:{id}:cancel` Pub/Sub → cancel 本地 ctx → eino runner 退出 → `UpdateRunStatus(cancelled)` + 兜底 `CancelRunningRun`（幂等）+ `PublishEnd(cancelled)`。
- **run_events 落库**：终态时把 run 全程事件（带 seq）`CopyFrom` 批量插 `run_events`；Redis Stream 仍留 1h TTL 供断线重连。

### 心跳

独立 goroutine 每 `heartbeat_interval_seconds` 执行 `UPDATE runs SET last_heartbeat_time=NOW() WHERE worker_id=$1 AND status='running'`（一条 SQL 覆盖该 Worker 所有 running run）。失败 WARN + 下次重试，不影响主循环。`/metrics` 的 `worker_heartbeat_timestamp` 反映上次成功时刻。

### /metrics 指标

| 指标 | 类型 | 说明 |
|------|------|------|
| `worker_tasks_completed_total{status}` | Counter | 终态计数（success/failed/cancelled/timeout） |
| `worker_tasks_duration_seconds` | Histogram | run 墙钟时长 |
| `worker_concurrency_in_use` | Gauge | 在途 run 数（信号量水位） |
| `worker_heartbeat_timestamp` | Gauge | 上次成功心跳 Unix 秒 |
| `llm_tokens_total{model_provider,type}` | Counter | token 用量（input/output） |
| `llm_request_duration_seconds{model_provider}` | Histogram | LLM 请求时长 |
| `llm_errors_total{model_provider,error_class}` | Counter | LLM 错误计数 |

**无 `agent_id`/`run_id` 标签**（高基数会爆 Prometheus）。

### Cancel 通道指标与告警

cancel 采用双通道（Redis Stream 主 + 心跳兜底），健康度靠以下指标诊断：

| 指标 | 类型 | 含义 |
|------|------|------|
| `cancel_received_total{source}` | Counter | 收到的 cancel 请求总数（source ∈ `web`/`api`），gateway/admin 各自暴露 |
| `cancel_via_stream_total` | Counter | 主通道（XREAD）触发的 cancel 数，worker 暴露 |
| `cancel_via_heartbeat_total` | Counter | 兜底通道（心跳扫描 `interrupted` runs）触发的 cancel 数，worker 暴露 |

**告警阈值**（规则由 `add-monitoring-and-helm` 落地）：

| 条件 | 持续 | 级别 | 含义 |
|------|------|------|------|
| `cancel_via_heartbeat_total / cancel_received_total > 0.10` | 5min | P2 | Stream 主通道异常（Redis 抖动 / watchCancel 未及时启动），过多 cancel 落到兜底 |
| `cancel_via_heartbeat_total / cancel_received_total > 0.30` | 5min | P1 | Redis 严重异常，主通道基本失效 |

正常情况下兜底比例应 < 5%（兜底只在主通道漏信号时触发，幂等不重复 cancel）。

### 故障排查

| 现象 | 排查 |
|------|------|
| run 卡 running 不终态 | 查 `runs.worker_id`/`last_heartbeat_time`；心跳超时被 cronjob 重置（Phase 10）；`/metrics` 看 `worker_concurrency_in_use` 是否打满 |
| run 一直 failed `model_unavailable` | model API key 解密失败 → 查 `PHEROMONEAI_CRYPTO_ENCRYPTION_KEY` 一致性；provider 未注册 → 查 `RegisterAllBuiltinEinoProviders` |
| 事件不到 SSE 客户端 | 查 Redis Stream `XLEN run:{id}:stream`；`run:{id}:status` 是否 "ended"；Gateway Subscriber 重连日志 |
| cancel 不生效 | 查 `run:{id}:cancel` Stream（`XLEN run:{id}:cancel`，应有 1 条 `action=interrupt`）；Worker watchCancel XREAD 日志 `cancel_received`；兜底通道查 `cancel_via_heartbeat_total` 是否在涨（涨说明主通道漏了）；run 是否已 `interrupted` 但 Worker 未消费（Worker 崩溃 → cronjob 重置） |
| Worker 退出码非 0 | `pg.Open`/`streambridge.NewPublisher` 启动校验失败 → exit 1；pool 致命错误 → stop() 触发 shutdown |

## CronJobs（定时清理任务）

pheromoneai 的 7 个定时维护任务由独立 `cronjobs` binary 执行，K8s CronJob 调度（`-task=<name>` 单任务），PG Advisory Lock 保证多副本至多一个执行。任务跑完 push 指标到 Pushgateway（短任务，Prometheus 抓取窗口可能错过）。

### 任务清单

| 任务 | 调度 (CronJob) | lock_id | 作用 |
|------|:----:|:---:|------|
| `worker_heartbeat_timeout` | `* * * * *`（每分钟） | 1001 | 重置 `status='running'` 且心跳超 30s 的 run 为 pending（失联 Worker 兜底） |
| `eval_share_cleanup` | `0 2 * * *`（02:00） | 1006 | 物理删 `expires_at < NOW() - 7d` 的 eval 分享链接 |
| `a2a_session_gc` | `30 2 * * *`（02:30） | 1007 | 清 30 天未更新的 a2a session 的 checkpoints（runs 保留审计） |
| `memory_retention` | `0 3 * * *`（03:00） | 1004 | fact 数量上限淘汰（默认 100/组）+ 时效淘汰（低 confidence + 90 天）+ 显式过期 |
| `memory_vector_dedup` | `30 3 * * *`（03:30） | 1005 | 每 (uid,agent_id) 组 fact 两两 cosine > 0.95 去重，保留 confidence 高的 |
| `agent_purge` | `0 4 * * *`（04:00） | 1002 | 物理删 30 天前软删 Agent（事务级联清 runs/run_events/agent_memories + CASCADE 子表） |
| `team_purge` | `15 4 * * *`（04:15） | 1003 | 物理删 30 天前软删 Team（前提：Team 下无 agents，由 agent_purge 先跑保证） |

所有 `concurrencyPolicy: Forbid`。凌晨 02:00-04:15 低峰错峰；team_purge 在 agent_purge 之后（依赖前者清完 agents）。

### 配置（`cronjobs:` 段）

| 键 | 默认 | 说明 |
|----|:---:|------|
| `worker_heartbeat_timeout_seconds` | 30 | running run 心跳超时阈值 |
| `agent_purge_after_days` | 30 | Agent 软删后保留天数 |
| `team_purge_after_days` | 30 | Team 软删后保留天数 |
| `memory_max_per_user_agent` | 100 | 每 (uid,agent_id) fact 上限 |
| `memory_age_days` | 90 | fact 时效淘汰窗口 |
| `memory_min_confidence` | 0.7 | 时效淘汰的 confidence 下限 |
| `memory_vector_dedup_threshold` | 0.95 | 向量去重 cosine 相似度阈值 |
| `share_link_purge_after_days` | 7 | 分享链接过期后保留天数 |
| `a2a_session_gc_after_days` | 30 | a2a session 未更新阈值 |
| `batch_size` | 1000 | 每批处理行数 |
| `pushgateway_url` | "" | Pushgateway 地址（空=不 push） |

### 监控指标

| 指标 | 说明 |
|------|------|
| `cronjob_runs_total{task,status}` | 任务执行计数，status ∈ success/error/skipped（advisory lock 未拿到） |
| `cronjob_duration_seconds{task}` | 任务耗时直方图 |
| `cronjob_runs_reset_total` | 心跳重置的 run 数 |
| `cronjob_agents_purged_total` / `cronjob_teams_purged_total` | 物理清理的 Agent/Team 数 |
| `cronjob_memories_pruned_total{reason}` | fact 淘汰数，reason ∈ count/age/explicit |
| `cronjob_memory_dedup_removed_total` | 向量去重删除数 |
| `cronjob_share_links_purged_total` | 分享链接清理数 |
| `cronjob_a2a_sessions_cleared_total` | a2a session checkpoint 清理数 |

### 告警阈值

| 条件 | 告警级别 |
|------|---------|
| `cronjob_runs_total{status="error"} increases`（连续 2 次失败） | P2 |
| `cronjob_runs_total{status="skipped"} / cronjob_runs_total > 0.5`（5min） | P3 | skipped 偶发正常（多副本竞争），持续高比例说明调度重叠或任务跑太久 |
| `kube_job_failed` (kube-state-metrics) | P2 | K8s Job 失败（exit 1） |

详见 `docs/runbook/cronjob-troubleshooting.md`。
