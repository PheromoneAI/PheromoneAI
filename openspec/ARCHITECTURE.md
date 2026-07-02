# pheromoneai 架构总览

> 创建日期：2026-06-28
> 用途：apply 阶段编码的总览参考，明确进程拆分、路由归属、部署拓扑

## 1. 进程拆分（4 个 binary）

```
┌──────────────────────────────────────────────────────────────────┐
│                          K8s 集群                                  │
│                                                                  │
│  ┌─────────────────┐    ┌──────────────────┐                    │
│  │  Web (React)    │    │  External Client │                    │
│  │  浏览器         │    │  (Bearer/HMAC)   │                    │
│  └────────┬────────┘    └────────┬─────────┘                    │
│           │ JWT (OIDC)            │                              │
│  ┌────────▼─────────┐    ┌────────▼─────────┐                   │
│  │  Ingress (admin) │    │  Ingress (gateway)                   │
│  │ pheromoneai.x.com  │    │ api.pheromoneai.x.com                  │
│  └────────┬─────────┘    └────────┬─────────┘                   │
│           │ :8080                  │ :8081                       │
│  ┌────────▼─────────┐    ┌────────▼─────────┐                   │
│  │  admin           │    │  gateway          │                   │
│  │  cmd/admin       │    │  cmd/gateway      │                   │
│  │  高频迭代         │    │  低频稳定         │                   │
│  └────────┬─────────┘    └────────┬─────────┘                   │
│           │                        │                              │
│           └──┬─────────────────────┘                              │
│              │ 写 runs / 读配置                                    │
│              ▼                                                    │
│      ┌──────────────────┐      ┌───────────────────┐             │
│      │   PostgreSQL     │◄────►│   Worker          │             │
│      │   + pgvector     │      │   cmd/worker      │             │
│      └──────────────────┘      │   eino runner     │             │
│              ▲                  └───────────────────┘             │
│              │                                                    │
│      ┌───────┴──────────┐                                         │
│      │   CronJobs       │                                         │
│      │   cmd/cronjobs   │                                         │
│      │   定时清理        │                                         │
│      └──────────────────┘                                         │
│                                                                  │
└──────────────────────────────────────────────────────────────────┘
```

| Binary | 职责 | 端口 | 鉴权域 | 发布节奏 |
|--------|------|:----:|--------|:-------:|
| `admin` | B 端后台 API（Team/Agent/Skill/MCP/凭证管理/评估/沙盒/管理） | 8080 | JWT (OIDC) | **高频**（跟随 Web） |
| `gateway` | 外部入口（外部 API、A2A、callback、分享） | 8081 | Bearer / HMAC / ref_token / Service Token | **低频**（稳定） |
| `worker` | eino 执行引擎，无业务 HTTP（仅 /health + /metrics） | 8090 | — | 中频 |
| `cronjobs` | K8s CronJob 触发的定时任务（agent_purge / heartbeat_timeout 等） | — | — | 任务级 |

### 拆分理由

- **发布节奏隔离**：admin 改一行文案不应让外部 Bearer 客户端 / SSE 连接受影响
- **故障爆炸半径**：admin bug 不传染 gateway，反之亦然
- **资源隔离**：admin / gateway 独立 HPA + Limits
- **安全分级**：gateway 直接对外，admin 可仅内网；NetworkPolicy 不同
- **域名隔离**：B 端 `pheromoneai.example.com` vs 外部 `api.pheromoneai.example.com`

代码层面 `internal/` 共享，**单仓库单 release**。

---

## 2. 路由归属总表

### admin（端口 8080，JWT 鉴权域）

> Agent 能力关联端点（skills / mcp-servers / tool-groups）用 `team/name` 两段
> 命名（GitHub owner/repo 风格）：`name` 在 team 内唯一（部分唯一索引），跨 team
> 不歧义。其他 `/api/agents/:name/*` 端点（CRUD/生命周期/凭证）保持单段 `:name`
> 由 Phase 5 落地时定形。

| 路由 | 用途 | 中间件 |
|------|------|--------|
| `/api/auth/github/start` | OIDC 启动 | 公开 |
| `/api/auth/github/callback` | OIDC 回调 | state CSRF |
| `/api/auth/me` | 当前用户 | JWT |
| `/api/auth/verification-token` | 二次验证 token 签发 | JWT |
| `/api/onboarding` | 首登引导 | JWT |
| `/api/teams` | Team CRUD | JWT |
| `/api/teams/:tid/*` | Team 详情 / 成员 / 模型 | JWT + RequireTeamRole |
| `/api/agents/:name` | Agent CRUD（非 /runs） | JWT + RequireAgentRole |
| `/api/agents/:name/publish\|disable\|archive\|restore` | 生命周期 | JWT + RequireAgentRole(admin) |
| `/api/agents/:name/duplicate` | 复制 | JWT + RequireAgentRole(admin) |
| `/api/agents/:name/export` | 导出 | JWT + RequireAgentRole(read+) |
| `/api/teams/:tid/agents/import` | 导入 | JWT + RequireTeamRole(member+) |
| `/api/agents/:name/sandbox/runs/stream` | 沙盒 SSE | JWT + RequireAgentRole(write+) |
| `/api/agents/:name/tokens[/:id]` | Bearer Token 管理 | JWT + RequireAgentRole(admin) |
| `/api/agents/:name/access-key[/reveal\|reset]` | AK/SK 管理 | JWT + RequireAgentRole(admin) |
| `/api/agents/:name/members[/:uid]` | Agent 成员 | JWT + RequireAgentRole(admin) |
| `/api/agents/:name/memories` | 用户记忆查看 / 清空 / 触发 | JWT + RequireAgentRole |
| `/api/agents/:name/quota[/usage\|history]` | 配额配置 | JWT + RequireAgentRole(admin) |
| `/api/teams/:tid/agents/:name/skills` | 关联 Skill | JWT + RequireAgentRole(write+) |
| `/api/teams/:tid/agents/:name/mcp-servers` | 关联 MCP | JWT + RequireAgentRole(write+) |
| `/api/teams/:tid/agents/:name/tool-groups` | 关联 ToolGroup | JWT + RequireAgentRole(write+) |
| `/api/agents/:name/eval/*` | 评估 CRUD / 运行 / 进度 / 导出 / 分享 / 对比 | JWT + RequireAgentRole |
| `/api/eval/templates[/:tid][/use]` | 评估模板市场 | JWT |
| `/api/skills[/:sid]` | Skill 注册表 | JWT（Admin / Team Admin） |
| `/api/mcp-servers[/:id]` | MCP 注册表 | JWT + RequirePlatformAdmin（写） |
| `/api/threads/:tid/runs/:rid/join` | run 实时事件流（重连） | JWT + RequireAgentRole |
| `/api/threads/:tid/runs/:rid/cancel` | 内部 cancel | JWT + RequireAgentRole |
| `/api/admin/teams` | 平台 Admin 跨 Team | JWT + RequirePlatformAdmin |
| `/api/admin/teams/:tid/owner` | 指派 Owner | JWT + RequirePlatformAdmin |
| `/share/eval/:token` | 评估报告分享（无 ProLayout 独立页） | 公开 + token |
| `/health` `/ready` `/metrics` | 探针 | 公开（NetworkPolicy 限） |

### gateway（端口 8081，Bearer / HMAC / Service Token / ref_token 域）

| 路由 | 用途 | 中间件 |
|------|------|--------|
| `/api/v1/agents/:id/runs/stream` | 外部 SSE 执行 | Authenticator (Bearer/HMAC) + QuotaMiddleware |
| `/api/v1/agents/:id/runs/wait` | 外部同步执行 | 同上 |
| `/api/v1/agents/:id/runs/:rid` | 外部查询 run | 同上 |
| `/api/v1/agents/:id/runs/:rid/cancel` | 外部 cancel | Authenticator |
| `/api/v1/callbacks/mcp/:thread_id/:run_id` | MCP 异步回调 | ref_token 验签 + IP 限流 |
| `/a2a/tasks/send\|get\|cancel` | A2A 协议 | Service Token / Bearer / HMAC |
| `/a2a/agents` | A2A Agent 列表 | 同上 |
| `/agents/:agent_id/.well-known/agent-card.json` | Agent Card 公开端点 | JWT 或 Service Token（按可见性）|
| `/health` `/ready` `/metrics` | 探针 | 公开（NetworkPolicy 限） |

### worker（端口 8090，无业务 HTTP）

| 路由 | 用途 |
|------|------|
| `/health` | liveness |
| `/ready` | readiness（含 PG + Redis ping） |
| `/metrics` | Prometheus 抓取 |

### cronjobs（无 HTTP server）

通过 K8s CronJob `args=[-task=<name>]` 调度，跑完 push 到 Pushgateway 后退出。

---

## 3. 共享的 internal 包

| internal 包 | admin 用 | gateway 用 | worker 用 | cronjobs 用 |
|------------|:------:|:----------:|:--------:|:----------:|
| `internal/config` | ✅ | ✅ | ✅ | ✅ |
| `internal/logging` | ✅ | ✅ | ✅ | ✅ |
| `internal/store/pg` | ✅ | ✅ | ✅ | ✅ |
| `internal/store/redis` | ✅ | ✅ | ✅ | ✅ |
| `internal/httpserver` (共用 Server) | ✅ | ✅ | – (用轻量 mux) | – |
| `internal/auth` (OIDC + JWT 签发) | ✅ | – | – | – |
| `internal/agent/credentials` (Authenticator) | – | ✅ | – | – |
| `internal/agent/credentials` (Service Token 验签) | – | ✅ | – | – |
| `internal/agent/credentials` (Service Token 签发) | – | – | ✅ | – |
| `internal/gateway/middleware` (RBAC) | ✅ | – | – | – |
| `internal/streambridge.Subscriber` | ✅ (sandbox / join) | ✅ (外部 SSE) | – | – |
| `internal/streambridge.Publisher` | – | – | ✅ | – |
| `internal/memory.MemoryMiddleware` | – | – | ✅ | – |
| `internal/memory.Retriever` | – | – | ✅ | – |
| `internal/memory.Extractor` | – | – | ✅ | – |
| `internal/ratelimit.QuotaMiddleware` | – | ✅ (外部 v1 路由) | – | – |
| `internal/ratelimit.Reconciler` | – | – | ✅ | – |
| `internal/a2a` | – | ✅ | ✅ (Service Token 签发) | – |
| `internal/eval.Engine` | – | – | ✅ | – |
| `internal/eval` (handler) | ✅ | – | – | – |
| `internal/agent/callback.RefToken` | – | ✅ (验签) | ✅ (签发 + URL 拼接) | – |
| `internal/plugin.LoadCapabilities` | – | – | ✅ | – |
| `internal/plugin` (handler) | ✅ | – | – | – |
| `internal/worker` (pool / runner / heartbeat / cancel) | – | – | ✅ | – |
| `internal/cronjobs` | – | – | – | ✅ |

**关键约定**：

- `internal/agent/credentials` 同时提供"签发 Service Token"（Worker 用）+ "验签 Service Token"（gateway 用），按方法分离
- `internal/streambridge` Publisher / Subscriber 接口允许在不同进程使用
- `internal/auth`（OIDC + JWT 签发）仅 admin 用，gateway 验签复用 JWT_SECRET 但不签发
- 业务 handler 在 `internal/{domain}/handler/`，各 cmd main 按归属表 import + 装配

---

## 4. 部署拓扑（Helm Chart）

```
deploy/helm/pheromoneai/
├── templates/
│   ├── admin-deployment.yaml
│   ├── admin-service.yaml
│   ├── admin-ingress.yaml         # pheromoneai.example.com
│   ├── admin-pdb.yaml
│   ├── gateway-deployment.yaml
│   ├── gateway-service.yaml
│   ├── gateway-ingress.yaml       # api.pheromoneai.example.com
│   ├── gateway-pdb.yaml
│   ├── worker-deployment.yaml
│   ├── worker-service.yaml         # 仅 metrics
│   ├── cronjobs.yaml (7 个)
│   ├── pushgateway.yaml
│   ├── configmap.yaml
│   ├── secret.yaml
│   ├── servicemonitor.yaml         # admin + gateway + worker 三个抓取目标
│   └── prometheusrule.yaml
└── values.yaml
```

### Ingress 配置

| Ingress | 域名 | 路径 → 后端 |
|---------|------|-----------|
| admin-ingress | `pheromoneai.example.com` | `/api/*` → admin:8080 / `/share/*` → admin:8080 / `/*` → Web 静态 |
| gateway-ingress | `api.pheromoneai.example.com` | `/api/v1/*` → gateway:8081 / `/a2a/*` → gateway:8081 / `/agents/*/.well-known/*` → gateway:8081 |

两个 Ingress 完全独立，外部 DDoS / 异常流量不影响 admin。

### 独立发布节奏

`values.yaml`：

```yaml
admin:
  image:
    tag: 0.1.0-rc.5    # 高频 patch
gateway:
  image:
    tag: 0.1.0          # 稳定
worker:
  image:
    tag: 0.1.0
cronjobs:
  image:
    tag: 0.1.0
```

`helm upgrade --set admin.image.tag=0.1.0-rc.6` 仅滚动重启 admin Pod。

---

## 5. 启动期依赖检查

每个进程启动期 fail-fast 校验：

| 进程 | 必须配置（缺则 exit 2） |
|------|----------------------|
| admin | DB_URL / REDIS_URL / JWT_SECRET / MODEL_ENCRYPTION_KEY / AGENT_SK_ENCRYPTION_KEY / GITHUB_OAUTH_CLIENT_ID / GITHUB_OAUTH_CLIENT_SECRET |
| gateway | DB_URL / REDIS_URL / JWT_SECRET / MODEL_ENCRYPTION_KEY / AGENT_SK_ENCRYPTION_KEY |
| worker | DB_URL / REDIS_URL / MODEL_ENCRYPTION_KEY / AGENT_SK_ENCRYPTION_KEY |
| cronjobs | DB_URL / REDIS_URL |

JWT_SECRET 仅 admin / gateway 共享（admin 签发 + gateway 验签 Service Token）；worker / cronjobs 不需要。

---

## 6. 监控 instance label

所有暴露的 Prometheus 指标含 `instance` label：

```
http_requests_total{instance="admin", method="POST", path="/api/teams", status="201"}
http_requests_total{instance="gateway", method="POST", path="/api/v1/agents/:id/runs/stream", status="200"}
```

便于 Grafana 按进程切片，admin / gateway 流量对比一目了然。

---

## 7. apply 阶段对照表

写代码时按以下规则归位：

1. **新建一个 handler？** → 看路由前缀
   - `/api/v1/*` / `/a2a/*` / `/share/*` / `/.well-known/*` → gateway
   - 其他 `/api/*` → admin
2. **新建一个中间件？** → 看鉴权类型
   - JWT / RBAC → admin 用
   - Bearer / HMAC / Service Token / ref_token → gateway 用
   - 通用（RequestID / metrics / panic recover）→ httpserver 共用
3. **新建一个 internal 包？** → 按职责
   - 业务 handler → `internal/{domain}/handler/`
   - 后台逻辑（核账 / 提取 / 评估引擎）→ `internal/{domain}/`
   - 中间件 → `internal/httpserver/middleware/` 或 `internal/{domain}/middleware/`
4. **新建 main 调用？** → 看消费者
   - admin 业务需要 → `cmd/admin/main.go` import + 装配
   - gateway 业务需要 → `cmd/gateway/main.go` 同上
   - Worker 业务需要 → `cmd/worker/main.go` 同上

---

## 8. v0.2 演进点（不在 v0.1 范围）

- **进一步拆分**：如 channel-gateway（IM 渠道）独立 cmd
- **服务网格**：Linkerd / Istio
- **API Gateway 前置**：Kong / Traefik（按 path 路由到 admin / gateway）
- **跨集群联邦**：多公司 A2A
- **OpenTelemetry**：链路追踪全链
- **HPA**：admin / gateway 自动扩缩
- **多 binary 合并镜像**：若 CI 时长成为瓶颈

---

## 9. 总览图（一句话）

> pheromoneai = **4 个 Go binary**（admin / gateway / worker / cronjobs）+ **PG**（任务队列 + 配置 + 记忆向量）+ **Redis**（事件总线 + 缓存）+ **MinIO**（Skill 存储）+ **eino**（执行引擎库）+ **AntD Pro V6 Web**（React 19 + Umi 4）。
