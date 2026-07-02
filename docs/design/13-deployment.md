# D13. 部署与运维

## 13.1 K8s 部署拓扑

```
┌─────────────────────────────────────────────────────────────────────────┐
│                          K8s Namespace: pheromoneai                        │
│                                                                         │
│  ┌─────────────────────────────────────────────────────────────────┐   │
│  │                    Ingress (nginx-ingress)                       │   │
│  │                                                                  │   │
│  │  /api/*          → gateway-service:8001                          │   │
│  │  /               → frontend-service:3000                         │   │
│  └─────────────────────────────────────────────────────────────────┘   │
│                                                                         │
│  ┌──────────────────────┐  ┌──────────────────────┐                    │
│  │ Gateway Deployment    │  │ Frontend Deployment   │                    │
│  │ replicas: 2-5        │  │ replicas: 1-2         │                    │
│  │                       │  │                       │                    │
│  │ 资源:                 │  │ 资源:                 │                    │
│  │   cpu: 500m-1000m    │  │   cpu: 250m-500m     │                    │
│  │   mem: 512Mi-1Gi     │  │   mem: 256Mi-512Mi   │                    │
│  │                       │  │                       │                    │
│  │ 环境变量:             │  │                       │                    │
│  │   REDIS_URL=...       │  │                       │                    │
│  │   DATABASE_URL=...    │  │                       │                    │
│  │   WORKER_ENABLED=false│  │                       │                    │
│  └──────────────────────┘  └──────────────────────┘                    │
│                                                                         │
│  ┌──────────────────────────────────────────────────────────────────┐  │
│  │ Worker Deployment                                                 │  │
│  │ replicas: 3-10 (HPA 自动扩缩容)                                   │  │
│  │                                                                    │  │
│  │ 资源:                                                              │  │
│  │   cpu: 1000m-4000m  (eino 执行 + LLM 调用为 CPU 密集型)       │  │
│  │   mem: 2Gi-8Gi       (取决于并发任务数和 Agent 复杂度)              │  │
│  │                                                                    │  │
│  │ 环境变量:                                                          │  │
│  │   WORKER_ENABLED=true      # 启用 Worker 模式                       │  │
│  │   WORKER_ID=auto           # 自动生成 Pod UID                       │  │
│  │   DATABASE_URL=postgresql://...  # PostgreSQL 连接                  │  │
│  │   REDIS_URL=redis://...    # Redis 连接                            │  │
│  │   PLUGIN_DIR=/app/plugins  # 插件目录                               │  │
│  │                                                                    │  │
│  │ 健康检查:                                                          │  │
│  │   liveness:  /health (进程存活)                                    │  │
│  │   readiness: /health/ready (DB + Redis 连接正常)                    │  │
│  │                                                                    │  │
│  │ 优雅关闭:                                                          │  │
│  │   terminationGracePeriodSeconds: 120  (允许当前任务完成)            │  │
│  │   preStop hook: 标记当前任务为 pending (心跳停止后 CronJob 接管)     │  │
│  └──────────────────────────────────────────────────────────────────┘  │
│                                                                         │
│  ┌──────────────────────────────────────────────────────────────────┐  │
│  │ CronJob: task-heartbeat-checker                                   │  │
│  │ schedule: "*/1 * * * *"  (每分钟)                                  │  │
│  │                                                                    │  │
│  │ 资源:                                                              │  │
│  │   cpu: 100m                                                       │  │
│  │   mem: 128Mi                                                      │  │
│  │                                                                    │  │
│  │ 执行:                                                              │  │
│  │   UPDATE runs SET status='pending', worker_id=NULL                 │  │
│  │   WHERE status='running'                                           │  │
│  │   AND last_heartbeat_time < NOW() - INTERVAL '5 minutes'           │  │
│  └──────────────────────────────────────────────────────────────────┘  │
│                                                                         │
│  ┌──────────────────────────────────────────────────────────────────┐  │
│  │ CronJob: checkpoint-pruner                                         │  │
│  │ schedule: "0 3 * * *"  (每天凌晨 3 点)                              │  │
│  │                                                                    │  │
│  │ 资源:                                                              │  │
│  │   cpu: 100m                                                       │  │
│  │   mem: 128Mi                                                      │  │
│  │                                                                    │  │
│  │ 执行:                                                              │  │
│  │   每个 thread 只保留最新 1 个 checkpoint，删旧                       │  │
│  │   详见 08-database-schema.md §8.9                                  │  │
│  └──────────────────────────────────────────────────────────────────┘  │
│                                                                         │
│  ┌─────────────────┐  ┌──────────────────┐  ┌────────────────────┐     │
│  │ PostgreSQL       │  │ Redis             │  │ Prometheus +       │     │
│  │ (外部服务/托管)   │  │ (外部服务/托管)    │  │ Grafana            │     │
│  │                  │  │                   │  │                    │     │
│  │ 推荐:             │  │ 推荐:              │  │ 监控面板:          │     │
│  │  PG 14+          │  │  Redis 7+         │  │  - 任务积压量      │     │
│  │  4 vCPU / 16GB+  │  │  2GB+ 内存        │  │  - Worker 繁忙度   │     │
│  │  max_connections │  │  maxmemory-policy │  │  - 超时恢复次数    │     │
│  │  ≥ 640           │  │  = allkeys-lru     │  │  - P50/P99 延迟    │     │
│  │                  │  │                   │  │                    │     │
│  │ 内存构成:          │  │  Cluster/Sentinel  │  │                    │     │
│  │ 连接 640×5MB=3.2G │  │  VIP 对应用透明    │  │                    │     │
│  │ shared_buffers 4G │  │                   │  │                    │     │
│  │ work_mem + 其他 ~2G│  │                   │  │                    │     │
│  │ 总计建议 ≥ 16GB   │  │                   │  │                    │     │
│  └─────────────────┘  └──────────────────┘  └────────────────────┘     │
└─────────────────────────────────────────────────────────────────────────┘
```

## 13.2 K8s 资源配置文件

### 13.2.1 Gateway Deployment

```yaml
# k8s/gateway-deployment.yaml

apiVersion: apps/v1
kind: Deployment
metadata:
  name: gateway
  namespace: pheromoneai
spec:
  replicas: 2
  selector:
    matchLabels:
      app: gateway
  template:
    metadata:
      labels:
        app: gateway
    spec:
      terminationGracePeriodSeconds: 30
      containers:
        - name: gateway
          image: pheromoneai/gateway:v0.1.0
          ports:
            - containerPort: 8001
          env:
            - name: WORKER_ENABLED
              value: "false"                    # Gateway 不执行 Worker
            - name: DATABASE_URL
              valueFrom:
                secretKeyRef:
                  name: db-credentials
                  key: url
            - name: REDIS_URL
              valueFrom:
                secretKeyRef:
                  name: redis-credentials
                  key: url
            - name: STREAM_BRIDGE_BACKEND
              value: "redis"
            - name: GATEWAY_ENABLE_DOCS
              value: "false"
          resources:
            requests:
              cpu: 500m
              memory: 512Mi
            limits:
              cpu: 1000m
              memory: 1Gi
          livenessProbe:
            httpGet:
              path: /health
              port: 8001
            initialDelaySeconds: 10
            periodSeconds: 15
          readinessProbe:
            httpGet:
              path: /health/ready
              port: 8001
            initialDelaySeconds: 5
            periodSeconds: 10
---
apiVersion: v1
kind: Service
metadata:
  name: gateway-service
  namespace: pheromoneai
spec:
  selector:
    app: gateway
  ports:
    - port: 8001
      targetPort: 8001
```

### 13.2.2 Worker Deployment

```yaml
# k8s/worker-deployment.yaml

apiVersion: apps/v1
kind: Deployment
metadata:
  name: worker
  namespace: pheromoneai
spec:
  replicas: 3
  selector:
    matchLabels:
      app: worker
  template:
    metadata:
      labels:
        app: worker
    spec:
      terminationGracePeriodSeconds: 120        # 等待所有协程任务完成（考虑最坏情况）
      containers:
        - name: worker
          image: pheromoneai/worker:v0.1.0
          env:
            - name: WORKER_ENABLED
              value: "true"
            - name: WORKER_ID
              valueFrom:
                fieldRef:
                  fieldPath: metadata.name       # Pod 名作为 Worker ID
            - name: DATABASE_URL
              valueFrom:
                secretKeyRef:
                  name: db-credentials
                  key: url
            - name: REDIS_URL
              valueFrom:
                secretKeyRef:
                  name: redis-credentials
                  key: url
            - name: PLUGIN_DIR
              value: "/app/plugins"
            - name: HEARTBEAT_INTERVAL
              value: "5"
            - name: IDLE_POLL_INTERVAL
              value: "1"
            - name: WORKER_MAX_CONCURRENT_TASKS
              value: "20"                          # 每个 Worker 协程并发上限
          resources:
            requests:
              cpu: 250m
              memory: 2Gi
            limits:
              cpu: 2000m
              memory: 8Gi
          # 资源说明:
          #   - 单进程 + goroutine 并发，只能跑在 1 核上；多核分配给 Worker 是浪费
          #   - 真正的瓶颈是内存: 每任务约 50~100MB（Agent 状态 + Checkpoint 缓存），20 并发约 1~2GB
          #   - 真正的瓶颈是内存: 每任务约 50~100MB（Agent 状态 + Checkpoint 缓存），20 并发约 1~2GB
          #   - 如果 Agent 插件有 CPU 密集操作(本地推理/图片处理)，用 context.to_thread() 释放 GIL，不要加核
          #   - 扩容 = 加 Pod 数，不是给单个 Pod 加 CPU
          livenessProbe:
            httpGet:
              path: /health/live           # 需在 Worker 中实现，检查主循环是否在运行
              port: 8002
            initialDelaySeconds: 30
            periodSeconds: 30
            failureThreshold: 3            # 连续 3 次失败才重启
          # 实现要点:
          #   /health/live 不是检查 Python 解释器存活，
          #   而是检查 _last_heartbeat_time 是否在 30 秒以内。
          #   如果主循环死锁、事件循环阻塞、协程池僵死，
          #   心跳协程也会停 → 探针失败 → K8s 正确重启 Pod
          readinessProbe:
            httpGet:
              path: /health/ready
              port: 8002
            initialDelaySeconds: 10
            periodSeconds: 15
          lifecycle:
            preStop:
              exec:
                command:
                  - /bin/sh
                  - -c
                  - |
                    # 优雅关闭说明（无需额外执行逻辑，Worker 主进程处理 SIGTERM）:
                    # ① K8s 发送 SIGTERM → Worker 停止抢新任务
                    # ② 当前执行中的 goroutine 通过 context cancel 感知停止信号
                    # ③ 每个 goroutine 的 finally 块：flush EventBatcher（最多 30s）、publish_end、更新 runs.status
                    # ④ 所有 goroutine 完成 → 主循环退出 → Pod 终止
                    # ⑤ 120s 内未完成 → K8s SIGKILL 强制终止
                    #    未完成的任务心跳停止 → 5 分钟后 CronJob 回收
                    sleep 2  # 等待 SIGTERM 传递
          volumeMounts:
            - name: plugins
              mountPath: /app/plugins
              readOnly: true
      volumes:
        - name: plugins
          configMap:
            name: plugins-config
```

### 13.2.3 Worker HPA

协程并发模型下，每个 Worker 可同时处理 `MAX_CONCURRENT_TASKS`（默认 20）个任务。扩缩容决策基于 **任务积压量** 和 **Worker 饱和度** 双重指标：

```yaml
# k8s/worker-hpa.yaml

apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: worker-hpa
  namespace: pheromoneai
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: worker
  minReplicas: 3
  maxReplicas: 10
  metrics:
    # 指标 1: PENDING 任务积压量（全局指标，所有 Pod 报同一个值）
    # 公式: 总积压 > Worker数 × 并发容量 时扩容
    # 例: 3 Worker × 20 并发 = 60 容量，积压 > 60 时扩容
    # 注意: 全局指标必须用 type: Object，不能用 type: Pods
    #       type: Pods 会重复统计同一个值导致错误
    - type: Object
      object:
        metric:
          name: internal_pending_tasks      # 对应 7.4.2 Prometheus 指标名
        describedObject:
          apiVersion: v1
          kind: Service
          name: worker-metrics
        target:
          type: Value
          value: "60"                       # 总积压超过 60 → 扩容

    # 指标 2: Worker 活跃任务饱和度（每 Pod 独立值，用 type: Pods）
    - type: Pods
      pods:
        metric:
          name: internal_worker_saturation_ratio
        target:
          type: AverageValue
          averageValue: "0.8"

    # 指标 3: CPU 使用率
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 70
  behavior:
    scaleDown:
      stabilizationWindowSeconds: 300    # 缩容前稳定 5 分钟
      policies:
        - type: Percent
          value: 50
          periodSeconds: 60              # 每分钟最多缩容 50%
    scaleUp:
      stabilizationWindowSeconds: 0      # 扩容立即生效
      policies:
        - type: Percent
          value: 100
          periodSeconds: 30              # 每 30 秒可翻倍
```

**并发容量速查表**（假设 `MAX_CONCURRENT_TASKS=20`）：

| Worker 数 | 并发容量 | 适用场景 |
|-----------|---------|----------|
| 3 (min) | 60 | 日常负载 |
| 5 | 100 | 中等负载 |
| 10 (max) | 200 | 峰值负载 |

### 13.2.4 CronJob

```yaml
# k8s/cronjob-timeout.yaml

apiVersion: batch/v1
kind: CronJob
metadata:
  name: task-timeout-checker
  namespace: pheromoneai
spec:
  schedule: "*/1 * * * *"                 # 每分钟执行
  concurrencyPolicy: Forbid               # 不允许并发执行
  successfulJobsHistoryLimit: 3
  failedJobsHistoryLimit: 3
  jobTemplate:
    spec:
      template:
        spec:
          restartPolicy: Never
          containers:
            - name: checker
              image: pheromoneai/worker:v0.1.0
              command:
                - /app/bin/worker
                - timeout-checker
              env:
                - name: DATABASE_URL
                  valueFrom:
                    secretKeyRef:
                      name: db-credentials
                      key: url
                - name: TIMEOUT_MINUTES
                  value: "5"
              resources:
                requests:
                  cpu: 100m
                  memory: 128Mi
                limits:
                  cpu: 200m
                  memory: 256Mi
```

## 13.3 Docker Compose（开发环境）

```yaml
# docker/docker-compose-v2.yaml — 开发环境

version: "3.8"

services:
  # ── 基础设施 ──
  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_DB: internal
      POSTGRES_USER: internal
      POSTGRES_PASSWORD: internal
    ports:
      - "5432:5432"
    volumes:
      - pgdata:/var/lib/postgresql/data

  redis:
    image: redis:7-alpine
    command: redis-server --maxmemory 256mb --maxmemory-policy allkeys-lru
    ports:
      - "6379:6379"
    # 开发环境用单实例即可，生产用 Cluster

  # ── 应用服务 ──
  gateway:
    build:
      context: .
      dockerfile: deploy/docker/Dockerfile.gateway
      target: dev
    environment:
      WORKER_ENABLED: "false"
      DATABASE_URL: "postgres://internal:internal@postgres:5432/internal"
      REDIS_URL: "redis://redis:6379/0"
      STREAM_BRIDGE_BACKEND: "redis"
    ports:
      - "8001:8001"
    depends_on:
      - postgres
      - redis

  worker:
    build:
      context: .
      dockerfile: deploy/docker/Dockerfile.worker
      target: dev
    environment:
      WORKER_ENABLED: "true"
      DATABASE_URL: "postgres://internal:internal@postgres:5432/internal"
      REDIS_URL: "redis://redis:6379/0"
      WORKER_MAX_CONCURRENT_TASKS: "10"  # 开发环境降低并发，方便调试
    depends_on:
      - postgres
      - redis
    deploy:
      replicas: 3

  frontend:
    build:
      context: web
    environment:
      VITE_API_BASE_URL: "/api"
    ports:
      - "3000:3000"

  nginx:
    image: nginx:alpine
    ports:
      - "2026:80"
    volumes:
      - ./nginx-v2.conf:/etc/nginx/nginx.conf:ro
    depends_on:
      - gateway
      - frontend

volumes:
  pgdata:
```

## 13.4 监控

### 13.4.1 关键指标

| 指标 | 来源 | 告警阈值 |
|------|------|----------|
| `pending_task_queue_depth` | Prometheus gauge | > Worker数 × 20 持续 5 分钟 |
| `running_task_count` | Prometheus gauge | > Worker 数 × 20（超出容量） |
| `worker_saturation_ratio` | Prometheus gauge | > 0.9（Worker 接近满载） |
| `worker_count` | K8s metric | < 2 |
| `timeout_reset_count` | CronJob 输出 | > 0 持续 10 分钟 |
| `task_success_rate` | Prometheus counter | < 95% |
| `task_p99_duration_seconds` | Prometheus histogram | > 600 (10 分钟) |
| `redis_connected_clients` | Redis metric | > 100 |
| `db_connection_pool_utilization` | SQLAlchemy metric | > 80% |

### 13.4.2 Worker Prometheus 指标清单

使用 Go `prometheus/client_golang` 库（`github.com/prometheus/client_golang`）在 `internal/worker/metrics.go` 中注册以下指标：

| 指标名 | 类型 | 标签 | 说明 |
|--------|------|------|------|
| `internal_pending_tasks` | Gauge | — | PENDING 状态的任务积压量（全局） |
| `internal_running_tasks` | Gauge | `worker_id` | 当前正在执行的任务数（每 Worker） |
| `internal_worker_saturation_ratio` | Gauge | `worker_id` | 当前活跃任务数 / 最大并发数（饱和度） |
| `internal_worker_max_concurrent_tasks` | Gauge | `worker_id` | 每 Worker 配置的最大并发数 |
| `internal_task_duration_seconds` | Histogram | `status`（success/error） | 任务执行时长（秒），bucket: [1, 5, 10, 30, 60, 120, 300, 600, 1200] |
| `internal_task_completed_total` | Counter | `status`（success/error） | 任务完成计数 |
| `internal_task_timeout_reset_total` | Counter | — | 超时恢复（RUNNING → PENDING）计数 |
| `internal_heartbeat_latency_seconds` | Histogram | — | 心跳更新延迟（秒），bucket: [0.01, 0.05, 0.1, 0.5, 1.0] |

### 13.4.3 Grafana Dashboard 建议

```
┌────────────────────────────────────────────────────────────────┐
│                   pheromoneai Dashboard                        │
├────────────────────────────┬───────────────────────────────────┤
│                            │                                   │
│  ▲ PENDING Queue Depth     │  Task Duration (P50/P95/P99)      │
│  ┌──────────────────────┐  │  ┌─────────────────────────────┐  │
│  │ ████                  │  │  │ ▁▂▃▅▇█▇▅▃▂▁               │  │
│  └──────────────────────┘  │  └─────────────────────────────┘  │
│                            │                                   │
│  ▲ Worker Count            │  Success Rate (1h)               │
│  ┌──────────────────────┐  │  ┌─────────────────────────────┐  │
│  │ 5 active / 10 max    │  │  │ 97.3% ████████████████████  │  │
│  └──────────────────────┘  │  └─────────────────────────────┘  │
│                            │                                   │
│  Timeout Resets (1h)       │  Redis Operations / sec          │
│  ┌──────────────────────┐  │  ┌─────────────────────────────┐  │
│  │ 2                     │  │  │ ▁▃▂▅▇▇█▇▅▃▂▁              │  │
│  └──────────────────────┘  │  └─────────────────────────────┘  │
│                            │                                   │
└────────────────────────────┴───────────────────────────────────┘
```

## 13.5 告警规则

```yaml
# prometheus/alerts.yaml

groups:
  - name: internal_v2
    rules:
      - alert: HighPendingTaskQueue
        expr: internal_pending_tasks > 50
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "PENDING 任务积压超过 50"
          description: "当前积压 {{ $value }} 个任务，可能需要扩容 Worker"

      - alert: WorkerDown
        expr: internal_running_tasks{worker_id=~".+"} < 1
        for: 5m
        labels:
          severity: critical
        annotations:
          summary: "所有 Worker 没有正在执行的任务"
          description: "可能所有 Worker 都已崩溃"

      - alert: FrequentTimeoutResets
        expr: rate(internal_task_timeout_reset_total[10m]) > 0
        for: 10m
        labels:
          severity: warning
        annotations:
          summary: "持续发生超时恢复"
          description: "可能 Worker 负载过重或 DB/Redis 网络故障"

      - alert: LowSuccessRate
        expr: |
          rate(internal_task_completed_total{status="success"}[1h])
          / rate(internal_task_completed_total[1h]) < 0.95
        for: 15m
        labels:
          severity: critical
        annotations:
          summary: "任务成功率低于 95%"
          description: "过去 1 小时成功率 {{ $value | humanizePercentage }}"

      - alert: HighTaskDuration
        expr: histogram_quantile(0.99, rate(internal_task_duration_seconds_bucket[1h])) > 600
        for: 15m
        labels:
          severity: warning
        annotations:
          summary: "P99 任务延迟超过 10 分钟"
```

## 13.6 日志

Worker 和 Gateway 使用统一的结构化日志格式（JSON），便于日志聚合（ELK/Loki）：

```json
{
  "timestamp": "2026-06-11T10:30:00.123Z",
  "level": "INFO",
  "logger": "internal.worker.loop",
  "worker_id": "worker-7d9f8b-abc123",
  "run_id": "550e8400-e29b-41d4-a716-446655440000",
  "thread_id": "thread-abc-123",
  "event": "task_acquired",
  "priority": 0,
  "message": "Worker acquired task: run_id=550e84..."
}
```

## 13.8 生产容量评估（参考场景）

以下是一个典型生产场景的容量评估，所有推算基于 设计文档中已确定的参数，不做乐观假设。

### 13.8.1 场景设定

| 参数 | 值 | 来源 |
|------|-----|------|
| 注册用户 | 5 万 | 假设 |
| 日均对话量 | 10 万次 | 假设 |
| 活跃窗口 | 16 小时（08:00~24:00） | 典型 SaaS 分布 |
| 峰值/均值比 | 3× | 晚高峰集中 |
| 单次对话 Token | 输入 ~8,000 / 输出 ~2,000 | Agent 多步调用均值 |
| Token 日均总量 | ~10 亿（约 8GB 原始文本等价） | 100k × 10k |
| 上下文缓存命中率 | 70% | DeepSeek 默认策略 |
| LLM 模型 | DeepSeek V4 Flash | — |
| 计费（元/百万 token） | 输入 ¥1.0 / 输出 ¥2.0 / 缓存命中 ¥0.2 | 官方刊例价 |

### 13.8.2 并发推算

```
平均 QPS = 100,000 ÷ 16h ÷ 3600s = 1.74 次/秒
峰值 QPS = 1.74 × 3 ≈ 5.2 次/秒

单任务平均耗时: ~30 秒
（Agent 典型 8 节点 × 每节点 1 次 LLM 调用 × 单次 3~4 秒）

峰值并发 = 5.2 × 30 = 156 个任务同时执行
```

### 13.8.3 逐组件容量核对

**Worker 层**：

```
当前配置: 10 Pod × 20 协程 = 200 并发槽位
峰值需求: 156
余量: 22%

HPA 扩到 12 Pod: 240 槽位，余量 35%
```

**PostgreSQL**：

```
runs 表操作（控制范围内）:
  抢任务:     峰值 156÷30 ≈ 5 writes/s
  批量心跳:   10 Pod × 1/5s = 2 writes/s
  任务完成:   5 writes/s
  小计:      ~12 writes/s

eino Checkpoint（不控制的隐式负载）:
  每任务 8 节点 × 156 并发 ÷ 30s ≈ 42 writes/s
  Checkpoint 体积: 几十~几百 KB/次
  峰值 IO: 42 × 300KB ≈ 12 MB/s

全库总写: ~60 writes/s
单实例 PG（4 vCPU / 16GB / NVMe）: 可承载 ~20,000 writes/s
当前负载约占 0.3%
```

**Redis**：

```
峰值 156 并发 × 100 ops/s（EventBatcher 20ms 批量后） = 15,600 ops/s
单实例 Redis 基准: ~100,000 ops/s
负载率: ~16%
```

**Gateway**：

```
峰值 SSE 连接: 156 条
2 个 Gateway Pod 分摊，每 Pod ~78 条
远低于单 Pod 万级上限
```

### 13.8.4 成本拆分

| 项目 | 月消耗（百万 token） | 单价（元/百万） | 月费用（元） |
|------|:--:|:--:|:--:|
| 输入 — 缓存命中（70%） | 16,800 | ¥0.2 | 3,360 |
| 输入 — 缓存未命中（30%） | 7,200 | ¥1.0 | 7,200 |
| 输出 | 6,000 | ¥2.0 | 12,000 |
| **LLM 合计** | 30,000 | — | **22,560** |

```
月消耗推导:
  日均 10 亿 token × 30 天 = 300 亿/月 = 30,000 百万/月
  输入占 80% = 24,000 百万/月 → 其中 70% 缓存命中
  输出占 20% = 6,000 百万/月
```

| 基础设施 | 规格 | 月费估算（元） |
|------|------|:--:|
| PG（托管） | 4 vCPU / 16GB / 200GB SSD | ~1,500 |
| Redis（托管） | 2GB / 高可用透明代理 | ~800 |
| Worker × 10 | 每 Pod 250m CPU / 2~8GB 内存 | ~3,000 |
| Gateway × 2 | 每 Pod 500m CPU / 512MB 内存 | ~800 |
| 前端 + Gateway | 低配 | ~500 |
| **基础设施合计** | — | **~6,600** |

> 基础设施为云托管保守估算。Worker 费用为变动项（随对话量线性增长），LLM 费用为主要变动成本。

**总月费**: LLM ~22,560 + 基础设施 ~6,600 = **~29,000 元/月**

### 13.8.5 瓶颈与扩展路径

按扩展顺序排列会最先触达的约束：

| 顺序 | 瓶颈 | 触发条件 | 解决方案 | 改动范围 |
|:--:|------|------|------|:--:|
| 1 | Worker 并发槽位 | 峰值并发 > 200 | 加 Pod（改 HPA maxReplicas） | 运维层，一行 YAML |
| 2 | PG 连接数 | Worker > 16 Pod | PgBouncer | 运维层 |
| 3 | Redis 单实例 ops | 峰值并发 > 600 | Redis Cluster | 运维层，应用透明 |
| 4 | PG Checkpoint IO | 峰值并发 > 7.5 万 | PG 分片（Citus） | 数据层 |
| 5 | Worker 集群规模 | Pod > 1000 | 多集群 / 降低协程密度 | 运维层 |
| — | Advisory Lock 碰撞 | 已消除（UUID → int4×2 → 64位） | — | — |

### 13.8.6 Thread 串行化的量化分析

pheromoneai 中同一 `thread_id` 只允许一个 RUNNING 任务，这个约束源于 eino Checkpoint 的数据依赖——后续任务必须基于前序任务的完整状态才能正确执行。

在上述场景中：

```
Top 1% 高频用户 = 500 人
假设同一时刻有 20 人在高频操作（不等回复连续发消息）
每人 1 个 RUNNING + 平均 0~2 个排队 = 约 30 个排队任务

排队延迟 = 30 个 ÷ 200 槽位 × 30s ≈ 4.5 秒平均额外等待
```

**实际影响更小**：大多数用户看到回复后才发下一条，消息间隔远大于 Agent 执行时间。排队只发生在"连发消息不等回复"的极端使用模式中，在 5 万用户规模下不是体验瓶颈。

如果未来需要缓解：路径不在 架构层面，而在 Agent 设计层面——将单任务拆分为可并行的子任务（如长文档拆段并行改写），缩短单任务耗时即自然缩短排队。

## 13.9 PgBouncer 连接池集成

### 13.9.1 什么时候需要

协程并发模型下，DB 连接数 = Pod 数 × 协程数 × 2。当总连接数超过 PG `max_connections` 安全阈值（建议不超过 500）时，需要 PgBouncer 做事务级连接池。

```
触发条件: Pod 数 × MAX_CONCURRENT_TASKS × 2 > 500
例: 16 Pod × 20 × 2 = 640 → 需要

不需要: 10 Pod × 20 × 2 = 400 → SQLAlchemy 连接池直接扛
```

### 13.9.2 零代码改动

```
改前: DATABASE_URL=postgres://user:pass@pg-service:5432/internal
改后: DATABASE_URL=postgres://user:pass@pgbouncer-service:6432/internal
```

SQLAlchemy 的 session、事务、ORM、advisory lock 完全感知不到中间多了一个代理。

### 13.9.3 为什么 transaction 模式与 advisory lock 兼容

```
Worker 的 fetch_and_lock_task 事务:

  BEGIN
    pg_try_advisory_xact_lock(hi, lo)   ← 事务级锁
    FOR UPDATE NOWAIT
    UPDATE status='running'
  COMMIT                                 ← 锁释放 + 连接归还池

关键: _xact 后缀 = 锁绑在事务上，不绑在连接上
      事务 COMMIT → 锁自动释放 → 连接归还 PgBouncer
      下一个事务从池里拿另一条连接 → 开新 advisory lock
      锁不会跨事务残留 → 连接切换无副作用
```

与 PgBouncer 冲突的常见反例（pheromoneai 不存在）：`SET` 会话级变量、游标、`LISTEN/NOTIFY` 会话级订阅、长事务。pheromoneai 不依赖任何一种。

### 13.9.4 Sidecar 部署

```yaml
# k8s/worker-deployment.yaml — 加 PgBouncer sidecar

containers:
  - name: worker
    env:
      - name: DATABASE_URL
        value: "postgres://user:pass@127.0.0.1:6432/internal"
        # 指向本地 PgBouncer sidecar，不走 service

  - name: pgbouncer
    image: pgbouncer/pgbouncer:1.22
    ports:
      - containerPort: 6432
    volumeMounts:
      - name: pgbouncer-config
        mountPath: /etc/pgbouncer
    resources:
      requests:
        cpu: 100m
        memory: 64Mi
      limits:
        cpu: 500m
        memory: 256Mi

volumes:
  - name: pgbouncer-config
    configMap:
      name: pgbouncer-config
```

```ini
# pgbouncer.ini — ConfigMap
[databases]
internal = host=pg-service port=5432 dbname=internal

[pgbouncer]
listen_addr = 0.0.0.0
listen_port = 6432
auth_type = md5
auth_file = /etc/pgbouncer/userlist.txt

pool_mode = transaction        # ← 关键：事务结束立即归还连接
default_pool_size = 20         # PG 侧每数据库常驻 20 条连接
max_client_conn = 500          # 应用侧最多 500 条
max_db_connections = 50        # PG 侧最多 50 条（多个 PgBouncer 分摊）
```

**为什么每个 Pod 挂一个 sidecar 而不是独立 service？**

```
独立 service:
  所有 Worker → PgBouncer Cluster → PG
  多一次网络跳转，引入新故障点

Sidecar:
  Worker → localhost:6432 → PG
  网络跳转在 Pod 内部（localhost），无额外延迟
  每个 Pod 自己的连接池，故障隔离
  不用维护 PgBouncer 集群
```

## 13.10 大规模部署配置参考（3 万并发）

### 13.10.1 前提

以下配置基于 当前设计，不改任何应用代码。仅调整环境变量、HPA、K8s 资源量。

### 13.10.2 关键参数

| 参数 | 值 | 计算依据 |
|------|-----|------|
| `MAX_CONCURRENT_TASKS` | 50 | 内存 50 × 80MB = 4GB，8GB limit 余量充足 |
| Worker Pod 数 | 600 | 30,000 ÷ 50 = 600 |
| PgBouncer | 每 Pod 一个 sidecar | transaction pooling |
| PG 真实连接 | 400~500 | 600 Pod × 20 pool_size ≈ 12,000 应用连接 → PgBouncer 池化为 500 |
| Redis Cluster 分片 | 10~12 | 30,000 × 1.5 连接 ÷ 每分片 5,000 连接 ≈ 9，加余量取 10~12 |
| PG | Citus 4 分片 | Checkpoint IO 4.1GB/s ÷ 4 = 1GB/s/分片，NVMe 舒适 |

### 13.10.3 K8s 拓扑

```
┌──────────────────────────────────────────────────────────────────┐
│                    K8s Namespace: pheromoneai-scale                  │
│                                                                  │
│  Gateway Deployment:        5 Pods (每 Pod 扛 6,000 SSE)          │
│  Worker Deployment:       600 Pods (每 Pod 50 协程)               │
│  Worker HPA:          min 300 / max 700                           │
│                                                                  │
│  ┌─────────────────┐ ┌──────────────────┐ ┌──────────────────┐   │
│  │ Citus Coordinator│ │ Redis Cluster    │ │ PgBouncer        │   │
│  │ (1~2 PG 实例)    │ │ (10~12 分片)     │ │ (每 Worker       │   │
│  │                  │ │                  │ │  一个 Sidecar)   │   │
│  ├─────────────────┤ │                  │ │                  │   │
│  │ Citus Shard × 4  │ │                  │ │                  │   │
│  │ (各 8 vCPU/32GB/ │ │                  │ │                  │   │
│  │  500GB NVMe)     │ │                  │ │                  │   │
│  └─────────────────┘ └──────────────────┘ └──────────────────┘   │
└──────────────────────────────────────────────────────────────────┘
```

### 13.10.4 组件规格

| 组件 | 实例数 | 规格 | 备注 |
|------|:--:|------|------|
| Worker Pod | 600 | 2GB req / 8GB limit, 250m CPU | 50 协程/Pod |
| Gateway Pod | 5 | 1GB / 2 CPU | 每 Pod ~6k SSE |
| PgBouncer | 600 Sidecar | 256MB limit | 每 Pod 配一个 |
| Citus Coordinator | 2 | 4 vCPU / 16GB | 查询路由，高可用 |
| Citus Shard | 4 | 8 vCPU / 32GB / 500GB NVMe | 扛 Checkpoint IO |
| Redis Cluster | 12 shard × 2 (主+从) | 每 shard 8GB | 扛 90k 连接 + 3.6M ops/s |

### 13.10.5 总资源估算

```
CPU:      600 × 0.25 + 5 × 2 + 2 × 4 + 4 × 8 ≈ 200 cores
内存:     600 × 8 + 5 × 2 + 2 × 16 + 4 × 32 + 24 × 8 ≈ 5 TB
存储:     4 × 500GB (Citus) + 24 × 32GB (Redis) ≈ 2.8 TB
Pod 总数: ~800
```

### 13.10.6 扩容路径

```
当前 200 并发    → 7.8 场景 156 峰值          10 Pod × 20 协程
轻量扩容 1,000   → 加 Pod + 调 MAX_CONCURRENT  20 Pod × 50 协程
中等扩容 5,000   → Redis Cluster 8 分片        100 Pod × 50 协程
重度扩容 30,000  → Citus + PgBouncer          600 Pod × 50 协程
极限扩容 50,000+ → Citus 8 分片 + Redis 16 分片 + 1,000 Pod

每个阶段只加资源，不动代码。
补 PgBouncer/Citus 都是改连接字符串 + 运维部署，应用层零改动。
```
