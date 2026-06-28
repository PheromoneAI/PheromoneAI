# 运维手册

> agentmesh 部署与配置参考。进程拆分见 [`openspec/ARCHITECTURE.md`](../openspec/ARCHITECTURE.md)。

## 配置说明

agentmesh 采用分层配置，优先级从低到高：

```
configs/default.yaml  →  configs/{AGENTMESH_ENV}.yaml  →  AGENTMESH_* 环境变量  →  --config <path>
```

- **`configs/default.yaml`**：所有字段的安全默认值（仅基础设施级：host、port、连接池、超时），**不含任何密钥**。
- **`configs/{env}.yaml`**：按 `AGENTMESH_ENV` 选择的环境覆盖（`development` / `staging` / `production`），合并到 default 之上。
- **`AGENTMESH_*` 环境变量**：覆盖任意 YAML 字段。命名规则：`AGENTMESH_` 前缀 + 下划线分隔的嵌套路径，如 `AGENTMESH_DATABASE_HOST` → `database.host`。
- **`--config <path>`**：CLI flag，优先级最高。指定后**替换** YAML 基底（不再读 `configs/`），但环境变量仍可叠加覆盖。

### 敏感字段来源约束

**密钥类字段（DB 密码、加密主密钥、JWT secret、API Key）禁止写入 YAML**，仅允许从环境变量或 K8s Secret 注入：

- 若 YAML 中检测到 `password` / `secret` / `api_key` / `token` 等敏感 key，启动时写一条 WARN 日志（不阻止启动，留可追溯记录）。
- 各 binary 启动期 fail-fast 校验：缺关键字段直接退出码 2，不监听任何端口。

### 环境变量清单

完整清单见 [`configs/.env.example`](../configs/.env.example)。关键项：

| 环境变量 | 用途 | 必填于 |
|---------|------|--------|
| `AGENTMESH_ENV` | 选择环境覆盖文件 | 全部（建议） |
| `AGENTMESH_DATABASE_HOST` / `_PORT` / `_NAME` / `_USER` | PG 连接 | 全部 |
| `AGENTMESH_DATABASE_PASSWORD` | PG 密码（**仅 env**） | 全部 |
| `AGENTMESH_REDIS_URL` | Redis 连接 URL | 全部 |
| `AGENTMESH_REDIS_PASSWORD` | Redis 密码（**仅 env**） | Redis 需认证时 |
| `AGENTMESH_HTTP_PORT` | HTTP 端口（admin 8080 / gateway 8081） | admin / gateway |
| `AGENTMESH_WORKER_CONCURRENCY` | Worker 并发数（>0） | worker |
| `AGENTMESH_LOGGING_LEVEL` | 日志级别（debug/info/warn/error） | 全部 |
| `AGENTMESH_LOGGING_FORMAT` | 日志格式（json/text） | 全部 |
| `AGENTMESH_JWT_SECRET` | JWT 签名密钥（**仅 env**） | admin / gateway |
| `AGENTMESH_MODEL_ENCRYPTION_KEY` | 模型 API Key 加密主密钥 | admin / gateway / worker |
| `AGENTMESH_AGENT_SK_ENCRYPTION_KEY` | Agent AK/SK 加密主密钥 | admin / gateway / worker |
| `AGENTMESH_GITHUB_OAUTH_CLIENT_ID` / `_SECRET` | GitHub OIDC | admin |

> JWT / 加密密钥 / OIDC 字段在各自的后续 proposal（crypto-jwt / model-management / agent-credentials / oidc-github-login）落地后才会被强制校验。

### 各进程启动期必填项

| 进程 | 缺则 exit 2 |
|------|------------|
| admin | `app.name` / `app.env` / `logging.level` / `logging.format` / `http.port` |
| gateway | 同 admin |
| worker | `app.name` / `app.env` / `logging.*` / `worker.concurrency` |
| cronjobs | `app.name` / `app.env` / `logging.*` |

## 日志

- **格式**：JSON，输出到 stdout（K8s 侧 Promtail 采集到 Loki）。
- **固定字段**：`time` / `level` / `msg` / `service` / `version`，外加业务上下文。
- **trace**：`trace_id` / `span_id` 从 context 提取（v0.1 手动注入，后续接 OTel）。
- **脱敏**：所有 key 名含 `password` / `secret` / `api_key` / `apikey` / `token` / `access_key` / `refresh_token`（不区分大小写，子串匹配）的日志属性，值自动替换为 `***redacted***`，包括 `slog.Group` 内嵌字段。

示例：

```json
{"time":"2026-06-28T10:30:00.123Z","level":"INFO","msg":"run started","run_id":"abc","agent_id":"xyz","service":"agentmesh-gateway","version":"v0.1.0"}
```

启动 banner（每个 binary 启动后第一条 INFO）：

```json
{"level":"INFO","msg":"starting","commit":"abc1234","env":"production","pid":12345,"service":"agentmesh-gateway","version":"v0.1.0"}
```
