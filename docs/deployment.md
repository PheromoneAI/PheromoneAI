# Deployment

pheromoneai 部署为 4 个独立 Go binary（admin / gateway / worker / cronjobs），单仓库单 release，每个 binary 一个 distroless 镜像。生产部署用 Helm chart；本地开发用 docker-compose 或 `make dev`。

## 快速部署（Helm）

### 前置

- Kubernetes 1.27+
- Helm 3.14+（已验证 helm v4）
- kube-prometheus-stack（提供 ServiceMonitor + PrometheusRule CRD）— 可选，仅监控
- cert-manager（Ingress TLS，Let's Encrypt）— 可选
- 已构建并推送的 4 个镜像：`pheromoneai/admin:0.1.0`、`pheromoneai/gateway:0.1.0`、`pheromoneai/worker:0.1.0`、`pheromoneai/cronjobs:0.1.0`

### 步骤

```bash
# 1. 拉取 chart 依赖（Postgres / Redis / MinIO / Pushgateway）
cd deploy/helm/pheromoneai
helm dependency build

# 2. 生成所需 secrets（一次性）
JWT_SECRET=$(openssl rand -hex 32)
ENC_KEY=$(openssl rand -base64 32)
DB_PASSWORD=$(openssl rand -hex 16)
REDIS_PASSWORD=$(openssl rand -hex 16)

# 3. 安装
helm install pheromoneai . \
  --namespace pheromoneai --create-namespace \
  --set secrets.jwt_secret="$JWT_SECRET" \
  --set secrets.model_encryption_key="$ENC_KEY" \
  --set secrets.database_password="$DB_PASSWORD" \
  --set secrets.redis_password="$REDIS_PASSWORD" \
  --set admin.ingress.host=pheromoneai.example.com \
  --set gateway.ingress.host=api.pheromoneai.example.com

# 4. 验证
kubectl get pods -n pheromoneai
kubectl get cronjobs -n pheromoneai
```

> Secrets 也可用 sealed-secrets / Vault 注入，不通过 `--set` 传明文。见下方 [Secrets 管理](#secrets-管理)。

### 域名与 Ingress

| Ingress | 域名 | 路径 | 后端 |
|---------|------|------|------|
| admin | `pheromoneai.example.com` | `/api`、`/share`、`/*` | admin:8080 |
| gateway | `api.pheromoneai.example.com` | `/api/v1`、`/a2a`、`/agents` | gateway:8081 |

两个 Ingress **物理隔离**（独立 Ingress 资源 + 独立域名），外部 API 的 DDoS / 异常流量不会影响 B 端 Web 用户。TLS 默认开（cert-manager 注解在 `admin.ingress.annotations` / `gateway.ingress.annotations` 配置 cluster-issuer）。

## admin / gateway 独立扩缩与发布节奏

拆分架构的核心运维收益：admin 高频迭代（周级，跟 Web）不影响 gateway（季度级，稳定）。

### 独立 image tag override

`values.yaml` 每个 binary 有独立 `image.tag`，默认继承全局 `image.tag`：

```yaml
image:
  tag: "0.1.0"        # 全局默认

admin:
  image:
    tag: "0.1.0-rc.4" # admin 高频 patch，override
gateway:
  image:
    tag: ""           # 空 → 继承全局 0.1.0（稳定不变）
```

### 只发 admin 镜像

```bash
# 构建并推送 admin 新 tag
docker build -t pheromoneai/admin:0.1.0-rc.5 --target admin .
docker push pheromoneai/admin:0.1.0-rc.5

# 仅滚动重启 admin，gateway / worker 完全不动
helm upgrade pheromoneai deploy/helm/pheromoneai \
  --reuse-values \
  --set admin.image.tag=0.1.0-rc.5
```

### 扩缩

- admin / gateway：`kubectl scale deploy/pheromoneai-admin --replicas=4`（或 HPA，v0.2）
- worker：`kubectl scale deploy/pheromoneai-worker --replicas=6`（任务可重抢，SKIP LOCKED）
- PDB：admin + gateway 各 `minAvailable=1` 保证滚动更新不中断；worker 无 PDB（任务可重抢）

## Secrets 管理

admin / gateway / worker / cronjobs **共享同一份 Secret**（同一份 `JWT_SECRET` 用于 OIDC + Service Token 互验；同一份 `ENCRYPTION_KEY` 用于 model API key / agent SK / 分享链接密码加密）。

| Secret key | 用途 | 注入方式 |
|------------|------|---------|
| `jwt_secret` | JWT HS256 签名（OIDC + Service Token） | `--set` 或 sealed-secret |
| `model_encryption_key` | AES-256-GCM base64(32 bytes)，加密 model API key / agent SK / 分享密码 | `--set` 或 sealed-secret |
| `github_oauth_client_id` / `_secret` | GitHub OIDC（仅 admin） | `--set` 或 sealed-secret |
| `database_password` / `redis_password` | DB / Redis 密码 | `--set` 或 sealed-secret |
| `object_store_access_key` / `_secret_key` | MinIO / S3 凭证 | `--set` 或 sealed-secret |

**不在 values.yaml 提交明文**。`secret.yaml` 模板对 `jwt_secret` / `model_encryption_key` / `database_password` 用 `required` 强制注入，缺失则 `helm install` 失败（fail loud，不静默跑空 secret）。

## 外部托管依赖（生产）

v0.1 chart 自带 Postgres / Redis / MinIO（all-in-one）。生产推荐用托管实例：

```yaml
# values-prod.yaml
postgresql:
  enabled: false
externalPostgres:
  host: pg.prod.internal
  port: 5432
  database: pheromoneai

redis:
  enabled: false
externalRedis:
  url: redis://:pwd@redis.prod.internal:6379/0

minio:
  enabled: false
externalObjectStore:
  endpoint: s3.us-east-1.amazonaws.com
  bucket: pheromoneai-skills-prod
```

`_helpers.tpl` 的 `postgresHost` / `redisURL` / `objectStoreEndpoint` 自动切换 bundled vs external。

## 本地开发（docker-compose）

见 `docs/development.md`。开发路径用 docker-compose 跑 Postgres + Redis + MinIO，`make dev` 启动 admin + gateway + worker 三进程；Helm 是生产部署路径。

## 验证部署

```bash
# 健康探针
kubectl exec deploy/pheromoneai-admin -- wget -qO- localhost:8080/ready
kubectl exec deploy/pheromoneai-gateway -- wget -qO- localhost:8081/ready
kubectl exec deploy/pheromoneai-worker -- wget -qO- localhost:8090/ready

# /metrics
kubectl exec deploy/pheromoneai-admin -- wget -qO- localhost:8080/metrics | head
kubectl exec deploy/pheromoneai-worker -- wget -qO- localhost:8090/metrics | grep worker_

# CronJob 手动触发
kubectl create job --from=cronjob/pheromoneai-agent-purge pheromoneai-agent-purge-manual -n pheromoneai
kubectl logs job/pheromoneai-agent-purge-manual -n pheromoneai
```
