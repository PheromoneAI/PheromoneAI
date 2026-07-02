# Runbook — 常见故障处置

pheromoneai 运维故障处置手册。每条含：症状、定位、处置、验证。告警级别见 [observability.md](../observability.md)。

## WorkerHeartbeatLag（P1）

**症状**：`WorkerHeartbeatLag` 告警触发；worker `/ready` 可能仍 200（探针活，pool 卡）。

**定位**：
```bash
# 确认心跳滞后
kubectl exec deploy/pheromoneai-worker -- wget -qO- localhost:8090/metrics | grep worker_heartbeat_timestamp
# 查 worker 日志（OOM / 死锁 / LLM 卡）
kubectl logs -l component=worker --tail=200 -n pheromoneai | grep -E "error|panic|heartbeat"

# 看在飞任务数
kubectl exec deploy/pheromoneai-worker -- wget -qO- localhost:8090/metrics | grep worker_concurrency_in_use
```

**处置**：
1. 若 OOM（`OOMKilled` 事件）：扩 worker 内存 `kubectl set resources deploy/pheromoneai-worker --limits=memory=4Gi -n pheromoneai`，或扩副本 `kubectl scale deploy/pheromoneai-worker --replicas=6`。
2. 若 LLM provider 卡（`llm_request_duration_seconds` 高）：检查 provider 状态 / 限流，临时调小 `worker.concurrency`。
3. 若死锁（concurrency 满但无完成）：滚动重启 worker `kubectl rollout restart deploy/pheromoneai-worker -n pheromoneai`（任务可重抢，SKIP LOCKED 让其他 worker 接管）。

**验证**：`worker_heartbeat_timestamp` 恢复新鲜（`time() - worker_heartbeat_timestamp < 60`），告警清除。

## RedisDisconnected（P1）

**症状**：`RedisDisconnected` 告警；SSE 降级到 PG 兜底（延迟上升）。

**定位**：
```bash
kubectl get pod -l app.kubernetes.io/name=redis -n pheromoneai
kubectl exec deploy/pheromoneai-gateway -- wget -qO- localhost:8081/ready
# Redis 连接错误
kubectl logs -l component=gateway --tail=200 -n pheromoneai | grep -i redis
```

**处置**：
1. Redis Pod 重启 / 资源不足：扩 Redis 或重启。
2. 网络：检查 NetworkPolicy 是否误拒 gateway→redis:6379。
3. Redis 持久化满：扩 PVC。

**验证**：`increase(streambridge_redis_disconnected_seconds_total[5m])` 归零；SSE 恢复实时（subscribe_active 稳定）。

## AdminUnhealthy / GatewayUnhealthy（P1）

**症状**：readiness 探针失败持续 2m；Web / 外部 API 不可用。

**定位**：
```bash
kubectl describe pod -l component=admin -n pheromoneai | grep -A5 "Readiness\|Liveness\|Events"
kubectl logs -l component=admin --tail=200 -n pheromoneai | grep -E "error|panic"
# /ready 返回什么
kubectl exec deploy/pheromoneai-admin -- wget -qO- localhost:8080/ready
```

**处置**：
1. PG / Redis 依赖宕（`/ready` 检查 PG+Redis）：先修依赖。
2. 配置错误（secret 缺失 / config 解析失败）：看启动日志，补 secret `helm upgrade --set secrets.*=...`。
3. Pod CrashLoopBackOff：`kubectl describe pod` 看退出原因，修镜像 / 资源。

**验证**：`/ready` 返回 200；`probe_success{job="admin-readiness"} == 1`。

## CronjobFailure（P2）

**症状**：某 CronJob 距上次成功 > 2h。

**定位**：
```bash
kubectl get cronjobs -n pheromoneai
# 看最近的 Job
kubectl get jobs -n pheromoneai | grep agent-purge
kubectl logs job/pheromoneai-agent-purge-<ts> -n pheromoneai
```

**处置**：
1. 任务报错（PG 锁冲突 / 数据问题）：看日志修。
2. CronJob 没触发（schedule 写错）：`kubectl get cronjob -o yaml` 看 schedule。
3. 手动触发验证：`kubectl create job --from=cronjob/pheromoneai-agent-purge pheromoneai-agent-purge-manual -n pheromoneai`。

**验证**：`kube_cronjob_status_last_successful_time` 更新；距 `last_schedule_time` < 7200s。

## QuotaBreachStorm（P2）

**症状**：配额触发 > 10/5m。

**定位**：
```bash
# 哪个 Agent 触发最多
kubectl exec deploy/pheromoneai-gateway -- wget -qO- localhost:8081/metrics | grep agent_quota_breach_total
# 看 top callers（Redis）
# 调 admin API: GET /api/agents/:name/quota/usage
```

**处置**：
1. 客户端异常刷量：联系 caller，或临时调低 rpm_limit。
2. 配额设置过低（正常使用也触发）：调高 `agent_quotas` 对应维度。
3. 软限模式：确认是否误开硬限（`soft_limit=false`）。

**验证**：`sum(rate(agent_quota_breach_total[5m]))` 回落 < 10。

## LLMErrorRateHigh（P2）

**症状**：LLM 错误率 > 5% 持续 5m。

**定位**：
```bash
# 哪个 provider 错
kubectl exec deploy/pheromoneai-worker -- wget -qO- localhost:8090/metrics | grep llm_errors_total
kubectl logs -l component=worker --tail=200 -n pheromoneai | grep -i "llm\|model\|provider"
```

**处置**：
1. Provider 限流 / 宕机：切备用 model 或等恢复。
2. API key 失效：轮转 model API key（admin `/api/teams/:tid/models/:id/rotate-key`）。
3. 模型配置错：检查 `team_models` provider / model_name。

**验证**：`llm_errors_total` 速率回落；`errors / output_tokens < 0.05`。

## A2ATimeoutSpike（P2）

**症状**：A2A 调用超时 > 5/5m。

**定位**：
```bash
kubectl exec deploy/pheromoneai-worker -- wget -qO- localhost:8090/metrics | grep a2a_tasks_total
# 哪个 target Agent 慢
kubectl logs -l component=worker --tail=200 -n pheromoneai | grep a2a
```

**处置**：
1. target Agent 响应慢（其 worker 卡）：处置 target 侧 WorkerHeartbeatLag。
2. target Agent disabled / archived：检查 agent 状态。
3. Redis `run:status` Pub/Sub 丢：看 RedisDisconnected。

**验证**：`a2a_tasks_total{status="timeout"}` 速率回落。

## EvalRunFailureRate（P3）

**症状**：评估运行失败率 > 30%（15m）。

**定位**：
```bash
# 看失败 eval run
kubectl exec deploy/pheromoneai-admin -- wget -qO- localhost:8080/metrics | grep eval_runs_total
# eval run 详情（admin API: GET /api/eval/runs/:id）
```

**处置**：
1. 被测 Agent 回归：看 eval_run_results 的 assertion 失败原因。
2. 评估 harness 配置错（mock MCP / scenario）：修场景。
3. Judge model 失败（`eval_judge_latency_seconds` 高 / 错）：检查 judge model。

**验证**：失败率回落 < 30%。

## 通用排查

### 看 Pod 状态

```bash
kubectl get pods -n pheromoneai -o wide
kubectl describe pod <pod> -n pheromoneai   # Events 段看调度 / 镜像 / 探针
kubectl top pods -n pheromoneai             # CPU / 内存
```

### 看日志

```bash
kubectl logs -l component=admin -n pheromoneai --tail=100 -f
kubectl logs -l component=worker -n pheromoneai --since=10m | jq .
```

### 进入 Pod

distroless 镜像无 shell，用 `kubectl exec -- wget` 调本地端点，或 `kubectl debug` 附加 debug 容器。

### 滚动重启

```bash
kubectl rollout restart deploy/pheromoneai-admin -n pheromoneai    # 仅 admin
kubectl rollout status deploy/pheromoneai-admin -n pheromoneai
```

### 回滚

```bash
helm rollback pheromoneai <REVISION> -n pheromoneai
```
