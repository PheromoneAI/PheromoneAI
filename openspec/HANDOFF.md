# Apply 阶段交接指南

> 更新日期：2026-06-29
> 阶段：所有 33 个 OpenSpec change proposal 已生成完毕，进入 apply（编码实现）阶段
> 架构：4 进程拆分（admin / gateway / worker / cronjobs），详见 `openspec/ARCHITECTURE.md`

## 现状速览

| 类别 | 数量 | 位置 |
|------|:---:|------|
| 设计文档 | 17 份 | `docs/design/01-17.md` + `docs/requirements/01-04.md` |
| 能力 specs（主 spec） | 13 个 | `openspec/specs/{capability}/spec.md` |
| change proposals | **33 个** | `openspec/changes/{change-id}/` |
| 全量校验通过 | 46 items | `openspec validate --all --strict` |
| 架构总览 | 1 份 | `openspec/ARCHITECTURE.md` |

**proposal 生成阶段已结束**。剩下全部是编码工作。

---

## ★ 进程拆分（重要变更）

pheromoneai 后端按职责拆为 **4 个独立 Go binary**，详见 `openspec/ARCHITECTURE.md`：

| Binary | 职责 | 端口 | 鉴权域 | 发布节奏 |
|--------|------|:----:|--------|:-------:|
| `admin` | B 端后台 API（`/api/*` JWT 域） | 8080 | JWT (OIDC) | **高频**（跟随 Web） |
| `gateway` | 外部 API + A2A + 分享（Bearer/HMAC 域） | 8081 | Bearer / HMAC / Service Token / ref_token | **低频**（稳定） |
| `worker` | eino 执行引擎，无业务 HTTP | 8090 | — | 中频 |
| `cronjobs` | K8s CronJob 触发的定时任务 | — | — | 任务级 |

**拆分理由**：admin 高频迭代（运营文案 / Web 改版）不应让外部 Bearer 客户端 / SSE 连接受影响。代码层 `internal/` 共享，仅各 cmd main 装配路由组。

apply 时按 `openspec/ARCHITECTURE.md` 的路由归属表挂载 handler，**不要把 `/api/v1/*` 和 `/api/*` 混挂在同一个 cmd**。

---

## 新会话开场提示词

直接复制到新会话开场：

```
我准备开始 apply OpenSpec changes。
项目路径: /Users/machine3/Codes/github.com/PheromoneAI/PheromoneAI

请先 Read：
1. openspec/HANDOFF.md（本指南）
2. openspec/ARCHITECTURE.md（4 进程拆分 + 路由归属总表）
3. openspec/project.md（技术选型约束、UX 原则、设计审美）
4. openspec/AGENTS.md（apply 流程，若存在）

然后从 Phase 1 第一个 change（bootstrap-go-monorepo）开始按 tasks.md 实现。

注意：
- 后端按 ARCHITECTURE.md 拆 4 个 binary（admin / gateway / worker / cronjobs）
- 业务 handler 按路由归属表挂在 admin 或 gateway，不要混挂

每完成一个 change：
- 跑该 change 涉及的单元测试 / 集成测试
- 跑 `openspec validate <id> --type change --strict` 校验未跑偏
- 跑 `openspec archive <id>` 把 delta 合并到主 spec
- 创建一个 git commit（约定式 commit message）

每完成一个 phase 暂停同步进度，让我 review。
```

---

## Apply 顺序（严格按依赖）

### 强制串行

```
Phase 1 (Bootstrap, 6)
  ├─ bootstrap-go-monorepo
  ├─ bootstrap-config-and-logging
  ├─ bootstrap-postgres-and-redis
  ├─ bootstrap-http-server
  ├─ bootstrap-web-skeleton
  └─ bootstrap-ci-pipeline

Phase 2 (Schema, 4 顺序)
  ├─ add-schema-identity-org
  ├─ add-schema-agents
  ├─ add-schema-runs-and-runtime
  └─ add-schema-eval-and-config

Phase 3 (Auth/RBAC, 3 顺序)
  ├─ add-crypto-and-jwt-utilities
  ├─ add-oidc-github-login
  └─ add-rbac-middleware
```

### 各 Phase 内部可并行 vs 串行

| Phase | 名称 | 顺序约束 |
|:---:|------|---------|
| 4 | Team / Model / Plugin | 3 个可**并行**（建议先 team 验证 RBAC 通） |
| 5 | Agent 平台 | **串行**：crud → credentials → external-api |
| 6 | 执行引擎 | **串行**：streambridge → worker → gateway-sse |
| 7 | 跨进程协调 | cancel + async-callback **可并行** |
| 8 | 高级能力 | a2a / memory / eval **可并行**；rate-limit-quota 最后（依赖前三的 metadata） |
| 9 | 前端 | **串行**：auth-team → agent-detail → eval-panel |
| 10 | 运维 | cronjobs + monitoring-helm **可并行** |

### ★ 关键里程碑

完成 **Phase 6 第三个（`add-gateway-sse-and-sandbox`）** 后即可端到端跑通"沙盒第一个 Agent 对话"——这是 MVP 验收点，建议此处做完整集成测试 + 截图存档。

---

## 跑通顺序速记（最小路径）

如果只想最快验证可行性，按以下 18 个 proposal 完成可端到端跑通：

```
Phase 1 全部 6
Phase 2 前 3（schema-identity-org / schema-agents / schema-runs-and-runtime）
Phase 3 全部 3
Phase 4 全部 3
Phase 5 add-agent-crud-lifecycle + add-agent-credentials
Phase 6 全部 3 ★ 此处端到端跑通
```

剩余 15 个补齐高级能力 / 评估 / 前端 / 运维。

---

## 命令速记

```bash
cd /Users/machine3/Codes/github.com/PheromoneAI/PheromoneAI

# 看所有未归档 change
openspec list

# 查某个 change 详情
openspec show <change-id> --type change

# 校验单个
openspec validate <change-id> --type change --strict

# 全量校验
openspec validate --all --strict

# 归档（apply 完一个就跑一次，让主 spec 反映已实现的能力）
openspec archive <change-id>

# 跑 Go 测试
make test               # 单元测试
make integration-test   # testcontainers PG/Redis 集成

# 跑前端
cd web && pnpm dev
```

---

## proposal 清单（按依赖顺序）

### Phase 1: Bootstrap（6）

| Change ID | 关键决策 |
|-----------|---------|
| bootstrap-go-monorepo | Go 1.26 + 标准目录 + Makefile + golangci-lint v1.63 |
| bootstrap-config-and-logging | Viper v1.20 + slog JSON + 敏感字段脱敏 |
| bootstrap-postgres-and-redis | pgx/v5 + go-redis/v9 + golang-migrate v4 + sqlc v1.27 + pgvector |
| bootstrap-http-server | Gin v1.10 + 中间件链 + 健康双探针 + Graceful Shutdown |
| bootstrap-web-skeleton | AntD Pro V6 + Umi 4 + React 19 + utoo |
| bootstrap-ci-pipeline | GitHub Actions + distroless 镜像 + Trivy + dependabot |

### Phase 2: Schema（4）

| Change ID | 表 |
|-----------|---|
| add-schema-identity-org | users / user_identities / user_mappings / teams / team_members / agent_members（FK 延后） |
| add-schema-agents | agents / agent_api_tokens / skills_registry / mcp_servers / agent_skills / agent_mcp_servers / agent_memories(pgvector) / agent_quotas / team_models |
| add-schema-runs-and-runtime | runs / threads_meta / run_events / feedback / run_approvals / thread_data / company_config / checkpoints |
| add-schema-eval-and-config | eval_templates / eval_scenarios / eval_runs / eval_run_results / eval_step_results / eval_share_links / platform_channels / channel_routes + 3 个 builtin 模板 seed |

### Phase 3: 认证与 RBAC（3）

| Change ID | 关键内容 |
|-----------|---------|
| add-crypto-and-jwt-utilities | AES-256-GCM + HS256 JWT + HMAC + bcrypt + base62 工具 |
| add-oidc-github-login | GitHub OAuth2 + state CSRF + Admin 首次绑定 + /api/auth/* |
| add-rbac-middleware | RequireTeamRole / RequireAgentRole + Team Owner 短路 + LRU 30s 缓存 |

### Phase 4: Team / Model / Plugin（3，可并行）

| Change ID | 关键内容 |
|-----------|---------|
| add-team-management | Team CRUD + 成员管理 + onboarding 端点 + 平台 Admin 跨 Team 视图 |
| add-model-management | team_models CRUD + LLMProvider 工厂 + Anthropic/OpenAI/Qwen 三个实现 + AES 加密 |
| add-plugin-registry | Skills + MCP CRUD + ToolGroup 显式注册 + LoadCapabilities + S3/MinIO 上传 |

### Phase 5: Agent 平台（3，串行）

| Change ID | 关键内容 |
|-----------|---------|
| add-agent-crud-lifecycle | Agent CRUD + 状态机 + 复制 + 导入导出 + 软删除 |
| add-agent-credentials | Bearer Token + AK/SK + 二次验证 reveal + 异步 last_used_at |
| add-agent-external-api | `/api/v1/agents/{id}/runs/*` + Bearer/HMAC 双模认证 + Phase 6 替换契约 |

### Phase 6: 执行引擎（3，串行）★ MVP

| Change ID | 关键内容 |
|-----------|---------|
| add-streambridge-redis | Publisher / Subscriber + 20ms 微批量 + 1h TTL + 心跳 + PG 兜底 |
| add-worker-with-eino | Worker pool + Advisory Lock + eino runner + PG CheckpointStore + cancel registry |
| add-gateway-sse-and-sandbox | SSE 端点真实实现（替换占位）+ 沙盒 + join + Last-Event-ID 重连 |

### Phase 7: 跨进程协调（2，并行）

| Change ID | 关键内容 |
|-----------|---------|
| add-run-cancel-mechanism | cancel 双通道（Stream 主 + 心跳兜底）+ interrupt/rollback 状态机 |
| add-async-mcp-callback | ref_token JWT + inject run + 重复回调去重 + wait 同步 |

### Phase 8: 高级能力（4）

| Change ID | 关键内容 |
|-----------|---------|
| add-a2a-protocol | Agent Card + discover_agents + a2a_call + Service Token + external_event 异步回调 |
| add-memory-system | MemoryMiddleware + Redis Sorted Set 防抖 + LLM 提取 + 三层去重 + RRF 混合检索 |
| add-rate-limit-quota | QuotaMiddleware 4 维度 + Token 预占核账 + 软限模式 |
| add-eval-system | 评估引擎 + 12 确定性断言 + 5 LLM Judge + SSE 进度 + 分享链接 + 对比 |

### Phase 9: 前端（3，串行）

| Change ID | 关键内容 |
|-----------|---------|
| add-web-auth-and-team-pages | Login + OIDC 回调 + Onboarding + Team 列表/成员/模型 + Admin 跨 Team |
| add-web-agent-detail-tabs | Agent 详情 6 Tab + Monaco SOUL 编辑 + ChatWindow SSE + 凭证管理 |
| add-web-eval-panel | 场景编辑器 + 运行 Dashboard + 对比 + 模板市场 + 分享报告页 |

### Phase 10: 运维（2，可并行）

| Change ID | 关键内容 |
|-----------|---------|
| add-cronjobs-and-cleanup | 7 个清理任务 + Advisory Lock leader election + Pushgateway |
| add-monitoring-and-helm | /metrics 装配 + Grafana Dashboard + AlertManager 规则 + 完整 Helm Chart |

---

## 已确立的技术选型（不要再讨论）

### 后端

| 类别 | 选用 | 版本 |
|------|------|------|
| Go | golang | **1.26** |
| HTTP | gin-gonic/gin | v1.10+ |
| PG 驱动 | jackc/pgx | v5 |
| Redis | redis/go-redis | v9 |
| 迁移 | golang-migrate | v4.18+ |
| SQL 生成 | sqlc | v1.27+ |
| 配置 | spf13/viper | v1.20+ |
| 日志 | log/slog | 标准库 |
| JWT | golang-jwt/jwt | v5 |
| OIDC | coreos/go-oidc | v3 |
| LRU | hashicorp/golang-lru | v2 |
| LLM | eino (CloudWeGo) | go.mod 库 |
| 对象存储 | minio-go | v7 |
| Lint | golangci-lint | v1.63+ |

### 前端

| 类别 | 选用 | 版本 |
|------|------|------|
| 框架 | React | **19** |
| 应用框架 | Ant Design Pro V6 + Umi 4 (@umijs/max) | V6 / Umi 4 |
| UI | antd | v6 |
| 业务组件 | @ant-design/pro-components | v2+ |
| 服务端态 | @tanstack/react-query | v5 |
| 客户端态 | @umijs/max model | Umi 内置 |
| 图表 | @ant-design/charts | latest |
| 编辑器 | Monaco Editor | latest |
| 语言 | TypeScript | 5.6+ strict |
| 包管理 | pnpm | 9+ |

### 基础设施

| 类别 | 选用 |
|------|------|
| 数据库 | PostgreSQL 16 + pgvector |
| 缓存 | Redis 7 |
| 对象存储 | S3 / MinIO（Skill ZIP） |
| 容器 | distroless static-debian12:nonroot |
| 编排 | Kubernetes + Helm |
| CI | GitHub Actions |
| 监控 | Prometheus + Grafana + Loki |
| 调度 | K8s CronJob + Pushgateway |

---

## 设计审美/UX 准则（写 web 时必读）

1. **不用紫色 / 渐变 / 全黑 dark mode**（避免 AI 味）
2. **borderRadius=6**，不用 12+ 圆角
3. **优先系统中文字体**（PingFang SC / Microsoft YaHei）
4. **页面布局统一**：ProPageContainer + ProTable / ProForm / ProDescriptions
5. **关键属性必有 tooltip 说明**（可见性、配额、模型选择等）
6. **能有默认就默认**：表单字段尽量有合理 default value
7. **能后置就后置**：能 publish 时校验的不在 draft 创建时校验
8. **信息密度高**：Table size="middle"，不用 large
9. **少必填**：name + SOUL + visibility 三项就能建 Agent draft

详见 `openspec/project.md` 末尾「设计审美原则」段。

---

## Apply 过程的工作量分布

| 类别 | 占比 | 说明 |
|------|:---:|------|
| Go 编码（cmd / internal） | ~55% | 按 tasks.md 实现 handler / store / middleware / engine |
| 前端编码（web/src） | ~25% | 3 个 Phase 9 proposal |
| SQL / migration | ~5% | sqlc 生成 + 手写 migration（schema proposal 中已含 DDL） |
| 测试 | ~10% | unit + testcontainers 集成 |
| 部署 / 配置 | ~5% | Helm / Grafana / 告警规则 YAML |

---

## FAQ

**Q: apply 完一个 change 必须立即 archive 吗？**

A: 不必须。但**强烈推荐**：archive 把 delta 合入主 spec，让后续 proposal 看到的"现状"是已实现的能力，避免引用未来不存在的接口。

**Q: archive 后 change 目录消失了，怎么 review？**

A: archive 后目录移到 `openspec/changes/archive/<id>/` 保留，git log 可查。

**Q: tasks.md 中某个任务实现不了 / 设计有误怎么办？**

A: 优先级：
1. 在 tasks.md 中标记为 ❌ + 写原因
2. 如果是设计错误 → 修改 design.md 并补充 spec delta
3. 严重偏差 → 创建一个新 change 修订（不要硬改已 archive 的 spec）

**Q: 多人 apply 怎么协同？**

A: 按 phase 切片：A 做 Phase 1-3，B 做 Phase 4-6 等。同 phase 内有并行的 proposal 也可分工。注意 schema migration 序号别冲突（用 timestamp 命名）。

**Q: archive 时怎么处理一个 change 修改了多个 capability？**

A: OpenSpec archive 自动按 capability 拆分 delta 合入对应主 spec。无需手动。

---

## 关键里程碑节点

| 节点 | 完成什么 | 验收方式 |
|------|---------|---------|
| M1 | Phase 1-3 完 | `make test` 通过；可登录拿到 JWT；可调 `/api/health` |
| M2 | Phase 4 完 | 可创建 Team / 模型 / Skill；前端能看到 Team 卡片 |
| M3 | Phase 5 完 | 可创建 Agent / 发布；拿到 AK/SK + Bearer |
| M4 | Phase 6 完 ★ | **沙盒可与 Agent 对话**（端到端跑通） |
| M5 | Phase 7-8 完 | A2A 调用通；记忆跨 session 生效；评估面板可跑 |
| M6 | Phase 9 完 | Web 全功能可用（除监控外） |
| M7 | Phase 10 完 | helm install 一键部署；Grafana 看到指标 |

---

**Phase 8（高级能力）进度 1/3（eval）。** `add-eval-system` 落地评估面板：`internal/eval`（var_expander zip 展开 + `{{var}}` 替换、assertions 12 确定性断言 dispatch table、judge 5 LLM-as-Judge、share 32 字节 base64url token+bcrypt、comparator diff+suggestion+10min 内存缓存、mock_mcp 并发 /reset、metrics 5 指标、progress Pub/Sub 接口、engine 主循环、store 接口+DTO+错误码）+ `internal/eval/handler`（12 端点：场景 CRUD 6 + 模板 3 + 运行启动/列表/详情/cancel/SSE/export/report/share/compare，`/share/eval/:token` 公开独立路由组，`evalErrToHTTP` 把 6 sentinel 映射 httperr）+ `internal/store/pg/eval_store.go` + sqlc 生成（eval_scenarios/templates/runs/share_links）+ `internal/worker`（runner.Execute 分发 hook `metadata.eval_run_id`→`eval.Engine.Run` + `finalizeEvalTriggerRun` 仅 UpdateRunStatus 不 PublishEnd、Runner 实现 `eval.StepExecutor` ExecuteStep 复用 eino agent 构建 drainForEval 收 ToolCalls+usage、redisProgressPublisher `eval:{rid}:progress` Pub/Sub JSON envelope、noopJudgeClient v0.1 stub）+ cmd/admin 装配（evalRunLauncher 写触发 run source=eval metadata.eval_run_id）+ cmd/worker 装配 Engine + config EvalConfig+validateEval。**migration 0012** 补 `eval_runs.error_message`（0006 漏建，spec task 1.3 要求）。**11 个落地偏差**（tasks.md §21 标注）：① eval_runs.status 用 `completed` 非 `success`（0006 CHECK，spec 笔误）；② migration 0012 补 error_message 列（spec 假设"无新 migration"基于"6 表已建"，但 error_message 缺失是 schema gap）；③ handler 落 internal/eval/handler（非 internal/gateway/handler，不存在）；④ eval 进度独立 Pub/Sub（非 streambridge，Publisher 写 run stream 语义不符）；⑤ Engine 直接调 eino 经 StepExecutor（不写子 runs 进队列避 pool 槽位死锁，design 1.2 意图，production_run_ids 留空）；⑥ runner.Execute 分发 hook `evalEngine` 消费侧接口 + SetEvalEngine 注入（同 SetRegistry）；⑦ Judge noop stub（LLMProvider.Chat 是 Phase4 stub 返 ErrNotImplemented，真 judge 留后续）；⑧ runs.source='eval'（0005 CHECK 含）；⑨ StepOutcome 无 Error 字段（用 ExecuteStep 返回 error 避语义重复）；⑩ 修 2 个 pre-existing race/flaky（heartbeat waitFor 改等 ctxB.Err + recordingRunner.gate lock 下读局部变量）；⑪ httperr 不识别 eval sentinel 加 evalErrToHTTP helper。单测全过 + eval store 集成测试（testcontainers PG，6 表 CRUD+jsonb 往返+0012 列验证）+ lint 0（gocyclo<15 拆 dispatch table/executeTestCase/finalizeRun、gosec G115 ClampInt32、nilerr //nolint、noctx NewRequestWithContext、goimports、revive）+ openspec validate --strict 通过 + 已 archive（14 added，3 个冲突标题改名：与生产隔离/分享链接/评估对比 → 评估运行隔离实现/分享链接生成与访问/评估对比聚合）。**注意并行冲突**：eval/a2a/memory 都改 runner.go（分发 hook）+ cmd/worker/main.go，合并手工解。

## 上次会话遗留

**Phase 10 全部完成（add-cronjobs-and-cleanup + add-monitoring-and-helm 都 archive + 合并到 main，2/2）；Phase 8 全部完成（a2a + eval + memory + rate-limit-quota 全部 archive + 合并到 main，4/4）；Phase 7 全部完成；Phase 9.1 已 archive + commit。** 已 archive 的 change：
- `add-cronjobs-and-cleanup` ✅ — 7 个定时清理任务 + PG Advisory Lock leader election + Pushgateway（Phase 10 一之二）
- `add-monitoring-and-helm` ✅ — /metrics 装配 + Grafana Dashboard + AlertManager + Helm Chart（Phase 10 二之二）
- `add-a2a-protocol` ✅ — Agent Card + discover_agents + a2a_call + Service Token + external_event 异步回调（Phase 8 一之四）
- `add-memory-system` ✅ — 跨会话记忆（MemoryMiddleware hook + Redis 防抖队列 + LLM 提取 + pgvector RRF 混合检索 + SOUL 注入）（Phase 8 二之四）
- `add-eval-system` ✅ — 评估引擎 + 12 确定性断言 + 5 LLM Judge + SSE 进度 + 分享链接 + 对比（Phase 8 三之四）
- `add-rate-limit-quota` ✅ — QuotaMiddleware 4 维度 + Token 预占核账 + 软限模式 + callback IP 限流（Phase 8 四之四）
- `add-run-cancel-mechanism` ✅ — cancel 双通道（Stream 主 + 心跳兜底）+ interrupt/rollback 状态机
- `add-async-mcp-callback` ✅ — ref_token JWT + inject run + 重复回调去重 + wait 同步
- `add-web-auth-and-team-pages` ✅ — Phase 9 唯一可独立执行的前端 change（仅依赖 Phase 3-4 后端）
- `add-web-agent-detail-tabs` ✅ — Agent 详情 6 Tab + 创建向导 + 沙盒 SSE 聊天 + 凭证管理 + run 历史（Phase 9 二之三）

**Phase 8 全部完成（M5 达成：A2A 调用通 + 异步回调链路通 + 评估面板 + 跨会话记忆 + 配额限流）。** a2a/eval/memory/rate-limit 四 worktree 都改 runner.go + cmd/worker/main.go，合并手工解冲突：runner.go 四方 hook 共存（a2a 注入 a2a tools + Service Token + maybeA2ACallback；eval 检测 metadata.eval_run_id 分发 Engine；memory injectMemory step4.5 + enqueueMemory success hook；rate-limit finishRun 末尾 quotaReconciler.Reconcile + appendQuotaWarnEvent——各自 setter + 改 Execute/finishRun 不同位置，auto-merge + 手工解 struct 字段冲突）；cmd/worker/main.go 装配块四段并存；cmd/admin/main.go eval+memory+quota Register 共存；config Eval+Memory+RateLimit 字段共存。**migration 序号**：eval 用 0012（eval_runs.error_message），memory 用 0013（memory_context_types 放宽 agent_memories CHECK），rate-limit 无 migration（schema 全在 0004 agent_quotas + 0005 runs.metadata_json）。

下一步 **Phase 9.3 前端**（Phase 8 后端 + 9.2 全部就绪，解锁）：
- ~~`add-web-eval-panel` — 评估面板（eval 后端已就绪；9.2 已建 EvalTab 占位壳，9.3 task 2.1 替换为真实评估场景列表，合并时 EvalTab.tsx 手工解保留 9.3 版本）~~ ✅ **9.3 已完成 + 合并到 main**

**Phase 9 全部完成（9.1 auth-team + 9.2 agent-detail + 9.3 eval-panel，M6 达成：Web 全功能可用除监控外）。** 9.2 与 9.3 并行 worktree，合并到 main 时 6 处冲突手工解：`tabs/EvalTab.tsx`（9.2 占位壳 vs 9.3 redirect 实现，保留 9.3 但改用 props.name 兼容 9.2 调用方 `<EvalTab name={...} />`）+ `config/routes.ts`（auto-merge：9.2 的 /agents/:name 详情路由 + 9.3 的 eval 子页路由共存）+ `typings.d.ts`（9.2 Run/Credentials/Quota/Skill 段 + 9.3 Eval 段，手工拼接保留两者）+ `services/api/agent.ts`（9.2 的 useAgent 完整 CRUD hooks 与 9.3 的 useAgentByName 功能重叠，删 9.3 重复 hook，ScenarioEditor 改用 9.2 的 useAgent）+ `web/package.json`（auto-merge：9.2 @monaco-editor/react+react-markdown + 9.3 @ant-design/charts+file-saver 共存）+ `web/.eslintrc.js`（9.3 加 no-use-before-define functions:false，9.2 未碰，直接保留 9.3）+ `openspec/specs/web-frontend/spec.md`（9.2 Requirements + 9.3 的 12 个 eval Requirements 追加，validate 通过）+ `openspec/HANDOFF.md`（进度表 + 总结段合并）。

剩余未 archive change 全部通过 `openspec validate --all --strict`。

**已知预先存在的 flaky 测试**：`internal/worker.TestHeartbeat_CancelFallbackCancelsInterruptedRuns` + `TestPool_ConcurrencyOneSerializes` 曾是时序/race flaky（clean main 复现），**add-eval-system 已修复**（heartbeat waitFor 改等 ctxB.Err、recordingRunner.gate lock 下读局部变量），现 `-race` 稳定通过。

## Apply 进度

| Phase | Change | 状态 |
|-------|--------|:----:|
| 1 | bootstrap-go-monorepo | ✅ 已 archive + commit |
| 1 | bootstrap-config-and-logging | ✅ 已 archive + commit |
| 1 | bootstrap-postgres-and-redis | ✅ 已 archive + commit |
| 1 | bootstrap-http-server | ✅ 已 archive + commit |
| 1 | bootstrap-web-skeleton | ✅ 已 archive + commit |
| 1 | bootstrap-ci-pipeline | ✅ 已 archive + commit |
| 2 | add-schema-identity-org | ✅ 已 archive + commit |
| 2 | add-schema-agents | ✅ 已 archive + commit |
| 2 | add-schema-runs-and-runtime | ✅ 已 archive + commit |
| 2 | add-schema-eval-and-config | ✅ 已 archive + commit |
| 3 | add-crypto-and-jwt-utilities | ✅ 已 archive + commit |
| 3 | add-oidc-github-login | ✅ 已 archive + commit |
| 3 | add-rbac-middleware | ✅ 已 archive + commit |
| 4 | add-team-management | ✅ 已 archive + commit |
| 4 | add-model-management | ✅ 已 archive + commit |
| 4 | add-plugin-registry | ✅ 已 archive + commit |
| 5 | add-agent-crud-lifecycle | ✅ 已 archive + commit |
| 5 | add-agent-credentials | ✅ 已 archive + commit |
| 5 | add-agent-external-api | ✅ 已 archive + commit |
| 6 | add-streambridge-redis | ✅ 已 archive + commit |
| 6 | add-worker-with-eino | ✅ 已 archive + commit |
| 6 | add-gateway-sse-and-sandbox | ✅ 已 archive + commit |
| 7 | add-run-cancel-mechanism | ✅ 已 archive + commit |
| 7 | add-async-mcp-callback | ✅ 已 archive + commit |
| 8 | add-memory-system | ✅ 已 archive + commit |
| 9 | add-web-auth-and-team-pages | ✅ 已 archive + commit |
| 8 | add-a2a-protocol | ✅ 已 archive + commit |
| 8 | add-eval-system | ✅ 已 archive + commit |
| 8 | add-rate-limit-quota | ✅ 已 archive + commit |
| 9 | add-web-agent-detail-tabs | ✅ 已 archive + commit |
| 9 | add-web-eval-panel | ✅ 已 archive + commit |
| 10 | add-monitoring-and-helm | ✅ 已 archive + commit |
| 10 | add-cronjobs-and-cleanup | ✅ 已 archive + commit |

**Phase 3（认证与 RBAC）进度 3/3 ✅ 完成。** `add-rbac-middleware` 落地 Team/Agent 双层 RBAC：`internal/rbac`（`RequireTeamRole`/`RequireAgentRole`/`RequirePlatformAdmin`，决策树 平台Admin短路→Team Owner短路→role∈allowlist；agent name 解析 id vs name / team-scoped vs ambiguous；LRU 1024+30s TTL + `Invalidate{Team,Agent,All}`；403 仅返回错误码不泄露角色），`internal/store/pg` sqlc 生成 RBAC 查询 + `RBACStore`，admin main 实例化并暴露给后续业务 handler。无 migration（用 0002/0004 表）。单测全覆盖矩阵（admin/owner 短路、role 匹配/不匹配、非成员、缺 team_id、name 歧义、缓存命中、invalidate 刷新）+ testcontainers 集成（含端到端中间件矩阵跑真 PG）。lint 0，openspec 41/41。

**Phase 4（Team / Model / Plugin）进度 1/3。** `add-team-management` 落地 Team 子域：`internal/team`（types DTO+校验+错误码、`Store` 接口）+ `internal/team/handler`（Team CRUD / 成员管理 / onboarding / Agent 壳 / 平台 Admin 跨 Team），`internal/store/pg/team_store.go` 实现（`CreateTeamWithOwner` 单事务写 teams+team_members(owner)、软删除、count、admin 列表/指派 owner）；sqlc 生成 teams/team_members CRUD 查询；admin main 装配 `pg.NewTeamStore` + `teamhandler` 并挂载路由到 JWT 组。无 migration（复用 0002 teams/team_members + 0004 agents）。`team_id = "team-" + RandomBase62(6)`。成员变更同步 `rbac.InvalidateTeam` 立即生效；最后一个 Owner 保护 + 平台 Admin 指派兜底；删除前 `CountAgentsByTeam` 守卫。单测矩阵（fake store + 真 rbac，覆盖 invalid name/avatar、非成员 403、owner/admin PATCH、has_agents 409、cannot_grant/remove_owner、last_owner、onboarding、admin 指派）+ testcontainers 集成（create→add→patch→list→delete 全流程、软删不可见、有 Agent 409、admin 跨 Team 列表）。lint 0，openspec 40/40。

**Phase 4（Team / Model / Plugin）进度 2/3。** `add-model-management` 落地 Team 模型池 + LLMProvider 注册框架：`internal/model`（encryption KeyManager 复用单一 crypto.Cipher / MaskAPIKey、provider.go LLMProvider 接口 + RegisterProvider/GetProvider 注册框架、loader.go LoadModel + LRU 256/60s TTL + Invalidate、store.go Store 接口 + DTO + 错误码）、`internal/model/providers`（anthropic/openai/qwen 三 stub，v0.1 Chat 返回 ErrNotImplemented，Phase 6 替换为 eino 适配；builtin.go RegisterAllBuiltinProviders）、`internal/model/handler`（GET/POST/PATCH/DELETE /api/teams/:tid/models，RequireTeamRole guard，provider 校验/immutable，api_key rotate，删除引用检查 409 model_in_use，api_key_preview 脱敏，审计 model_changed）、`internal/store/pg/team_model_store.go` + sqlc 生成 team_models 查询；migration 0008 建 team_models 表 + agents.model_name 延迟 FK（ON DELETE SET NULL）。admin/worker main 装配 RegisterAllBuiltinProviders + KeyManager + Loader。无独立 MODEL_ENCRYPTION_KEY（复用 PHEROMONEAI_CRYPTO_ENCRYPTION_KEY）。单测矩阵（encryption 往返/错误密钥/掩码、provider 注册/重复 panic/未注册、loader not found/disabled/not registered/缓存命中/Invalidate/解密失败、handler 创建脱敏/非admin 403/invalid_provider/rotate_key/provider_immutable/in_use 409/delete 204/not_found）+ testcontainers 集成（CRUD 往返、密钥旋转后旧密文解密失败、agents 引用计数、软删 Agent 不计）。lint 0，openspec 10 added 无冲突。剩余 `add-plugin-registry`（Phase 4 最后一个，可并行但已是唯一剩余项）。

**Phase 4（Team / Model / Plugin）进度 3/3 ✅ 完成（M2 里程碑达成）。** `add-plugin-registry` 落地插件子域：`internal/plugin`（toolgroup.go Tool 接口 + RegisterGroup/GetGroup/ListGroups/重名 panic、store.go Store 接口 + DTO + 错误码、dto.go 请求响应 + 校验常量、skill_validator.go YAML frontmatter/UTF-8/1MB 校验、loader.go LoadCapabilities 8 步流程 + LRU 1024/60s TTL + errgroup 并行拉 SKILL.md + MCP headers 解密 + override 合并 + 三态 tool_groups、invalidation_subscriber.go Redis PSubscribe）、`internal/plugin/builtin`（RegisterAllBuiltinGroups，子包避 plugin↔web/file 循环）、`internal/plugin/tools/{web,file}`（stub Tool，web fetch_url 真实 SSRF dial 时 IP 二次校验防 DNS rebinding + 截断、file read/write 沙盒路径校验）、`internal/storage`（ObjectStore 接口 + s3_minio.go minio-go/v7 + bucket 启动校验/auto-create）、`internal/plugin/handler`（Skill CRUD multipart + source-aware builtin/organization + force 删除审计、MCP CRUD + headers 白名单加密/响应脱敏、agent 能力 PUT skills/mcp + PATCH tool-groups，team/name 两段路由）、`internal/store/pg/plugin_store.go` + jsonb.go helper（首个 JSONB store）+ sqlc 生成 skills/mcp_servers/agent_skills/agent_mcp_servers + agents tool_groups 查询；migration 0009 把 agents.tool_groups 改 nullable（解 NULL/[]/[...] 三态语义冲突）。admin main 装配 RegisterAllBuiltinGroups + OpenObjectStore + pluginHandler（loader=nil，靠 Redis Publish 让 worker 失效）；worker main 装配 RegisterAllBuiltinGroups + OpenObjectStore + Loader + InvalidationSubscriber goroutine。无独立加密密钥（复用 crypto.Cipher）。agent 能力端点用 `team/name` 两段命名（GitHub owner/repo 风格，name team 内唯一不歧义），同步更新 ARCHITECTURE 路由表。单测矩阵（toolgroup 注册/重名 panic、skill 校验合法/缺字段/超 1MB/非 UTF-8、web fetch SSRF 拦截/isAllowedIP、file 沙盒穿越/绝对路径/截断、loader 三态/并行失败 skip/headers 解密/override 合并/缓存命中/Invalidate、handler multipart 上传/超限/缺 frontmatter/source 判定/MCP 加密落库/响应脱敏/agent 能力 PUT/PATCH 未知组 400、storage URL 解析）+ testcontainers 集成（PG store CRUD/ReplaceAgentSkills 事务/tool_groups 三态/引用计数、MinIO+PG+Redis 全流程 上传→关联→LoadCapabilities 拿内容→改 skills→Pub/Sub 失效→重读、MCP headers 加密→LoadCapabilities 解密、Redis Publish→subscriber Invalidate）。docs: operations.md 加 MinIO/S3 段 + skill-authoring.md + mcp-integration.md。lint 0，openspec 38/38。Phase 4 全部完成（M2：可创建 Team/模型/Skill/MCP/ToolGroup）。

**Phase 3 全部完成**（M1 里程碑达成）。**Phase 4 全部完成**（M2 里程碑达成：可创建 Team / 模型 / Skill / MCP / ToolGroup，前端可见 Team 卡片）。迁移从 `0010` 起（Phase 5 起；0009 已被 add-plugin-registry 用于 agents.tool_groups nullable）。

**Phase 5（Agent 平台）进度 1/3。** `add-agent-crud-lifecycle` 落地 Agent 子域：`internal/agent`（types.go DTO+校验+错误码、lifecycle.go 状态机 `CanTransition` + `TransitionError`、store.go `Store` 接口 + `AgentRow`/`CreateAgentParams`/`UpdateAgentParams`/`ImportParams`/`AgentExportData` + `CredentialsHook` 接口 + `NoopCredentialsHook`）、`internal/agent/handler`（handler.go Handler+Register+Invalidator/ToolGroupLister 接口避 plugin 循环 import、crud.go create/list/public/get/patch/delete、lifecycle.go publish/disable/archive/restore + `runLifecycle` 共享路径、duplicate.go、import_export.go、helper.go defaultAgentIDGen/isUniqueViolation/clampMaxConcurrent/validateToolGroups/nowFn stub）、`internal/store/pg/agent_store.go`（事务 WithTx create/duplicate/import 共享 `createInTx`、`mergeUpdateParams` 拆 gocyclo、tool_groups 三态 `decodeToolGroups`/`toolGroupsBytes` 复用 jsonb helper、跨表校验 ResolveSkillByName/ResolveMCPByName/ResolveTeamModelByProviderName/TeamModelExists）；sqlc 追加 agents.sql（CreateAgent/GetAgentByID/GetAgentByTeamAndName/ListAgentsByTeam/CountAgentsByTeamFiltered/ListPublicAgents/UpdateAgent/UpdateAgentStatus/SoftDeleteAgent/GetAgentModelRef/ListAgentSkillRefs/ListAgentMCPRefs/CopyAgentSkills/CopyAgentMcpServers/GetTeamModelByProviderAndName）+ agent_members AddAgentMember + skills GetEnabledSkillByName + mcp GetEnabledMCPByName。无新 migration（复用 0004 agents/agent_members + 0008 team_models + 0009 tool_groups nullable）。admin main 装配 `newAgentHandler`（pg.AgentStore + rbac + pluginGroupLister 适配 + NoopCredentialsHook，invalidator=nil 靠 Redis publish 跨进程失效）。`RequireAgentRole` 不暴露 agent_id，handler 用 `rbacStore.ResolveAgent` 重解析（同 plugin handler）；PATCH visibility 二次校验用 `rbacStore.IsTeamOwner`/`GetAgentMemberRole` 判断 admin/owner。team handler 的 `/api/teams/:tid/agents` 占位移除（agent handler 接管，URL/中间件/错误码契约不变，team 测试探针改用 /members）。`agent_id = "agent-" + RandomBase62(6)` 重试一次。单测矩阵（lifecycle 转移矩阵 + TransitionError 携带 current/action、validate name/avatar 边界、create 默认值+admin 成员+name 冲突 409+非法 name 400、list 真实结果+status 过滤、public 仅 published+public、PATCH visibility write 拒/admin 过/忽略 status、delete 软删后 detail 404+list 0、publish draft→published/archived 拒 409+soul 422+disabled model 422、disable 仅 published、archive+restore、restore 仅 archived、duplicate 复制关联表+draft/private+name 冲突+跨 team 501、export 便携 JSON+Content-Disposition、import success+invalid schema+unmatched skills 422+model not matched 422、export→import 同名 409）+ testcontainers 集成（PG 全流程 create→list→get→patch→publish→disable→archive→restore→软删、duplicate→export→import 往返、publish 触发 creds hook display_once=true）。lint 0，openspec 37/37。剩余 Phase 5：add-agent-credentials（串行下一个）、add-agent-external-api。迁移从 0010 起。

**Phase 5（Agent 平台）进度 2/3。** `add-agent-credentials` 落地 Agent 凭证子域：`internal/agent/credentials`（bearer.go `GenerateBearerToken` agt-{base62}+SHA-256 hash+prefix、aksk.go `GenerateAKSK` AK-{16hex}+base62 SK + `EncryptSK`/`DecryptSK`/`SignHMAC` 复用 crypto.Cipher（单一 PHEROMONEAI_CRYPTO_ENCRYPTION_KEY，无独立 SK 密钥）、store.go `Store` 接口 + BearerRow/AKSKRow/CreateBearerParams、errors.go 8 个错误码 unauthorized/signature_invalid/nonce_reused/timestamp_drift/verification_required/reauthentication_required/agent_mismatch/agent_disabled + token_not_found、hooks.go `Hook` 实现 agent.CredentialsHook + `NoopHook`、middleware.go `Authenticator` Bearer 优先/HMAC 回落 + nonce Redis `SetArgs{Mode:NX}` 防重放 + agent_mismatch/agent_disabled 校验 + `lastUsedFlusher` sync.Map 去重 5s 批量 UPDATE + 2s graceful flush）、`internal/agent/credentials/handler`（Bearer CRUD POST/GET/DELETE /tokens[/:id]、AK/SK GET /access-key + POST /reveal（verification_token 二次验证）+ /reset、POST /api/auth/verification-token iat 5min 新鲜度 AWS recently-authenticated 模式；审计 slog token_revoked/sk_revealed INFO + aksk_reset WARN）、`internal/store/pg/credential_store.go` + sqlc agent_api_tokens.sql（InsertAgentToken/GetBearerByHash/GetAKSKByAccessKey/GetAgentAKSK/HasAgentAKSK/ListAgentTokens/RevokeAgentToken/ResetAgentAKSK/BatchUpdateTokenLastUsedAt/GetAgentStatusByID）。**CredentialsHook 接口扩展传 tx**：`OnFirstPublish(ctx, tx pgx.Tx, agentID)` + agent.Store 加 `RunInTx`/`UpdateStatusTx`，publish handler 用 BeginTx 包住 UpdateStatus+凭证生成（任一失败回滚 status，spec 事务一致性）。**AK/SK 存 agent_api_tokens 表（token_type='aksk'，非 agents 表——design「agents.access_key」是笔误）；agents 表无 access_key/secret_key_encrypted/last_rotated_at 列；agent_api_tokens 无 created_by 列（spec 笔误）；scopes 列 NOT NULL（nil→默认全部 scopes 数组而非 NULL）**。首次发布判断 = HasAgentAKSK。无新 migration（复用 0004 agent_api_tokens）。admin main 装配真实 `credentials.NewHook`（替换 NoopCredentialsHook）+ credHandler；gateway main 装配 `Authenticator`（cryptoDeps.Cipher 启动校验生效，v1 路由由 add-agent-external-api 挂 AuthMiddleware）。verification-token 端点 Phase 3 未落地（tasks 5.3「已落地」是错的），本 change 实现。HMAC 复用 crypto.SignRequest/VerifyRequest（body||ts||nonce 无换行，design 的 \n 是描述笔误）。单测（bearer 格式/唯一性、aksk 格式/加密往返/错误密钥、middleware Bearer 命中/revoke/mismatch/disabled/HMAC 通过/时间戳 drift/签名错/无凭证/双凭证忽略 HMAC）+ testcontainers 集成（PG+Redis：publish→SK+Bearer→HMAC 签名验证→Bearer 验证→nonce 重放 401→reset 旧 SK 失效→reveal 流程 vt 缺失/通过/复用→stale JWT 拒签发）。lint 0，openspec 36/36。剩余 Phase 5：add-agent-external-api（`/api/v1/agents/:id/runs/*` gateway 挂 AuthMiddleware + v1 handler + 接 last_used_at 写入）。迁移从 0010 起。

**Phase 5（Agent 平台）进度 3/3 ✅ 完成（M3 里程碑达成）。** `add-agent-external-api` 落地外部 run API 子域：`internal/agent/run`（types.go `Message{Role,Content}` 占位（eino 未引入，Phase 6 适配器转 schema.Message）+ `CreateRunInput`/`RunResult` + `Store` 接口（CreateRun/GetRun/GetRunStatus）、errors.go 错误码 empty_input/invalid_thread_id/run_not_found/run_timeout/agent_disabled + `IsTerminal(success|failed|cancelled)` + status 常量 + `SourceAPI="api"`、creator.go `Creator.CreateRun` 生成 run_id（`run-`+RandomBase62(12)）+ thread_id 缺省（`external-{agentID}-{base62}`）+ 序列化 input/metadata_json + 调 store）、`internal/agent/externalapi/handler`（handler.go `Handler`+`Register(g, auth)` 挂 `/api/v1/agents/:id/runs/*`（**`:id` 非 `:agent_id`**——Authenticator 中间件用 `c.Param("id")` 做 agent_mismatch）+ `validateRunRequest`（input 非空+role 非空+thread_id 1-128 无控制字符）+ `agentID`/`authMethod` 从 ctx 取（`credentials.CtxAgentID`/`CtxAuthMethod`）、stream.go `RunStream` SSE 头（text/event-stream + no-cache + keep-alive + X-Accel-Buffering:no）+ pending 事件 + 等 streamTimeout（默认 30s 可注入）+ timeout 事件 `worker_not_implemented`、wait.go `RunWait` CreateRun + `waitForTerminal` 每 pollInterval（默认 1s）轮询 GetRunStatus，终态→200+RunResult / waitTimeout（默认 300s）→504 run_timeout / ctx.Done()→返回、get.go `GetRun` scoped 查询跨 Agent/不存在→404 run_not_found）、`internal/store/pg/run_store.go` + sqlc runs.sql（CreateRun/GetRunByIDAndAgent/GetRunStatus，**scoped by assistant_id 防跨 Agent 枚举**）。**gateway main 从 mount=nil 改为 MountFunc 闭包挂 v1 路由**（去掉 `_ = authenticator`，装配 RunStore+Creator+externalAPIHandler，`Register(g, authenticator.AuthMiddleware())`）。无新 migration（复用 0005 runs）。**9 个落地偏差**（tasks/proposal 笔误，以 0005 schema + 中间件契约为准）：runs 列名 input/output（非 input_json/output_json）+ assistant_id（非 agent_id）+ 三 token 列（无 usage_json）；status 枚举 success/failed/cancelled（非 completed/canceled）；source 用 api（无 external_api）；路由 :id（非 :agent_id）；agent 状态校验依赖中间件（agent_disabled 403 合并软删+非 published，不区分 agent_not_found，handler 不重复校验）；handler 落 internal/agent/externalapi/handler（非 internal/gateway/handler，该目录不存在）；input 用自定义 Message（eino 未到）；stream/wait 超时可注入（默认=契约值，测试用短值）；rateLimit 不挂占位（注释 Phase 8 接入）。archive 时「错误码集合」Requirement 标题与 add-agent-credentials 已加的同名冲突→改 delta 标题为「外部 API 错误码集合」。单测（creator thread_id 生成/保留/metadata 字段/store 错误透传；handler empty_input/missing role/invalid_thread_id/stream pending→timeout+头/wait 终态 200/wait 超时 504/create 错误 500/get 命中/get 404，testStore 加 sync.Mutex 防 race）+ testcontainers 集成（PG+Redis+真 Authenticator：无认证 401、agent_disabled 403、Bearer 通过写 runs 行+metadata 字段+wait 轮询命中 success 返回 200+total_tokens、stream pending→timeout+GET 取回、跨 Agent GET 404）。lint 0（gocyclo<15/errorlint/errcheck/goimports 全过），openspec 9 added（改 1 标题避冲突）。docs/api.md 追加外部 API 段（Bearer+HMAC 调用示例+占位行为标注）。**Phase 5 全部完成（M3：可创建 Agent / 发布 / 拿到 AK/SK + Bearer / 调外部 API 拿 run_id）**。迁移从 0010 起（Phase 6 起）。下一步 Phase 6 第一个 change：`add-streambridge-redis`（Publisher/Subscriber + 20ms 微批量 + 1h TTL + 心跳 + PG 兜底），串行第一。

**Phase 6（执行引擎）进度 1/3。** `add-streambridge-redis` 落地跨进程事件管道传输层：`internal/streambridge`（types.go `StreamEvent`+`Publisher`/`Subscriber` 接口+`RunStatusChecker` 消费侧接口+事件类型常量 token/thinking/tool_call/tool_result/interrupt/error/end+Redis 键映射 streamKey/notifyChannel/cancelChannel/statusKey、sse.go `FormatSSEFrame` 多行 data 按 SSE 规范拆 `data:` 前缀 + 空 EntryID 省略 id 行（synthetic end）+ `HeartbeatFrame`、metrics.go 5 指标 `publish_total{event_type}`/`publish_latency_seconds`/`subscribe_active`/`buffer_size`/`redis_disconnected_seconds_total` 手动 NewRegistry 无 run_id 高基数标签、batcher.go `EventBatcher` 每 runID 分桶 + 20ms 窗口 + 1000 FIFO 丢弃 + flush pipeline + flush 失败保留缓冲、publisher.go `RedisPublisher` XADD pipeline（首条带 MAXLEN ~N Approx）+ PUBLISH notify + EXPIRE + `PublishEnd` 写 status key + `PublishCancel` 仅 PUBLISH 不碰 stream、subscriber.go `RedisSubscriber` SUBSCRIBE-before-XREAD 双重唤醒不漏 + XREAD non-blocking **Block=-1**（go-redis Block>=0 发 BLOCK，0=永久阻塞）+ 指数退避 500ms→8s max10 + 60s PG 兜底（Redis 不可达才查，`isTerminalStatus` 含 timeout 区别于 run.IsTerminal）+ `SubscribeCancel` 一次性、memory.go `MemoryBackend` 单进程开发用（同时实现 Publisher+Subscriber，进程内 channel）、factory.go backend redis/memory 选择 + K8s 集群 WARN）。`internal/config` 加 `StreamBridgeConfig`（backend/reconnect/batch/stream，ms/s 整数）+ setDefaults + envBoundKeys + `validateStreamBridge`（window_ms∈[1,200]/max_buffer∈[10,10000]/maxlen/ttl/reconnect 范围）。cmd/worker 装配 Publisher（streambridge_opts.go 转 Duration）、cmd/gateway 装配 Subscriber（Phase 6 后续 worker-with-eino/gateway-sse 接业务）。无新 migration（复用 0005 runs）。**关键决策**：① 接口在 streambridge 包定义（proposal/design/spec 三处明确，非 project.md 通用「接口在使用方定义」原则——以 change 文档为准，同 phase5 惯例）；② PG 兜底用本地 `isTerminalStatus`（含 timeout）+ `RunStatusChecker` 消费侧接口避 streambridge→run→pg 循环 import；③ `healthCheck` 可注入（`WithHealthCheck`，测试强制 unhealthy 触发 fallback，同 phase5 超时注入模式）；④ XREAD `Block: -1` 非 0（踩坑：0=永久阻塞致测试 180s 超时）；⑤ EventBatcher 单 mutex（非 per-bucket mutex）避 totalBuffered 锁顺序死锁——临界区极短（append/slice），50-100 并发 run 无 contention；⑥ `NewRedisPublisher` 用 `SetWriter` 打破 publisher↔batcher 构造循环（publisher 是自己 batcher 的 writer）；⑦ staticcheck S1016 `BatcherConfig(cfg)` 类型转换（两 struct 字段布局相同）；⑧ 重连端到端**不**用 testcontainers 容器 stop（脆），退避序列 `backoff()` 单测 + `TestSubscriber_LastEventIDResume` 续传集成测试覆盖逻辑。单测（sse 多行拆分/心跳/空 id、metrics 5 指标、batcher 20ms 批量/FlushRun 立即/1000 上限 FIFO 丢弃/flush 失败保留/buffer_size metric、memory 多订阅/lastEventID 续传/PublishCancel 一次性、subscriber backoff 序列 500ms→8s 封顶/isTerminalStatus）+ testcontainers Redis 集成（Publish 5 次→6 条 stream+status key、PublishCancel 不碰 stream+channel 送达、Subscribe 收到 token+end 顺序、lastEventID 续传仅收 >id、双重唤醒不漏 pre/post 事件、SubscribeCancel 一次性、PG 兜底触发（healthCheck=unhealthy+fake checker terminal）/Redis 健康跳过）。lint 0（gocyclo<15/errorlint errors.Is(redislib.Nil)/goimports/staticcheck 全过），openspec 9 added 无冲突，已 archive。docs: design 06 增补实现级时序图（正常推送/双重唤醒/PG 兜底）+ operations 增 Redis 容量评估（100 并发 run ~50MB Stream）。剩余 Phase 6：add-worker-with-eino（串行第二）、add-gateway-sse-and-sandbox（串行第三，M4 MVP 验收点）。

**Phase 6（执行引擎）进度 2/3。** `add-worker-with-eino` 落地 Worker eino 执行引擎：`internal/worker`（store.go `WorkerStore` 接口+`Run` 任务+`ErrNoTask`+`TerminalStatus`+`UpdateRunStatusParams`+`RunEventRecord`、pool.go `Pool` 信号量主循环（sem chan struct{}+FetchAndLock+ErrNoTask sleep+goroutine defer 释放槽位+`drain` 30s graceful）、runner.go `Runner.Execute` 加载顺序 Agent→status 校验→Model→Capabilities→eino agent→cancel 订阅→adk.NewRunner→Run(WithCheckPointID(thread_id))→`drainIterator` 消费 AsyncIterator→`finishRun` 终态+PublishEnd+BatchInsertRunEvents+`failRun` 短路、events.go `eventConverter` eino AgentEvent→StreamEvent 映射+seq 单调+`drainAssistantStream` 流式 chunk token/thinking/tool_call、agent_build.go `adk.NewChatModelAgent`(SOUL 作 system prompt+`ModelRetryConfig`)、heartbeat.go 5s ticker+`lastSuccessN` atomic+失败 WARN 重试、cancel.go `CancelMonitor.Watch` SubscribeCancel→本地 ctx cancel、id.go `WorkerID` HOSTNAME/hostname-pid、metrics.go 7 指标 `worker_tasks_completed_total{status}`/`worker_tasks_duration_seconds`/`worker_concurrency_in_use`/`worker_heartbeat_timestamp`/`llm_tokens_total{model_provider,type}`/`llm_request_duration_seconds`/`llm_errors_total` 无高基数标签、probe.go 加 `Registry()` 暴露给业务指标注册）、`internal/worker/checkpoint/pg_store.go` `adk.CheckPointStore` PG 实现（Get/Set，ErrNoRows→(nil,false,nil)）、`internal/store/pg/queries/runs_worker.sql`+`checkpoints.sql`+sqlc 生成（`FetchAndLock` CTE+SKIP LOCKED+NOT EXISTS thread 互斥、`UpdateRunStatus` WHERE status='running' 防覆盖、`BatchHeartbeat`、`CancelRunningRun` 幂等、`GetRunForWorker`、`UpsertCheckpoint`/`GetCheckpoint`）、`worker_store.go` 实现（`BatchInsertRunEvents` 用 pgx `CopyFrom` 非 sqlc 多 VALUES）。**migration 0010 建 checkpoints 表**（id varchar PK / data **bytea** 非 jsonb——eino checkpoint 是 gob 二进制 / updated_at）——0005 注释明确不建表，design「0005 已提供」是笔误。**model 包改造**：`eino_model.go` `EinoChatModel`=`einomodel.BaseChatModel` 别名+`EinoProviderFactory` 注册表+`LoadEinoModel`(复用 `loadRowAndKey` 解密+读行，独立 LRU 256/60s 缓存，返回 model+provider 名 metrics 标签)+`InvalidateEino`；providers/openai|claude|qwen 加 eino factory（eino-ext `NewChatModel`，claude 用 `claude` 包非 anthropic）。**保留 LLMProvider 不动**（handler 只用 `GetProvider` 校验 provider 名，不调 Chat）。`internal/plugin/einotool.go` `NewEinoTool` adapter（pheromoneai Tool Name/Description/Invoke(map)→eino InvokableTool Info/InvokableRun(jsonStr)，Tool 错误→`is_error` tool_result 不 fail run，//nolint:nilerr）。cmd/worker/main.go 装配 `RegisterAllBuiltinEinoProviders`+`checkpoint.NewPGStore`+`pg.NewWorkerStore`+`pg.NewAgentStore`+runner+pool+heartbeat+`NewMetrics(probe.Registry())`，SIGTERM graceful shutdown（probe.Run 主 goroutine + pool/heartbeat goroutine + defer 关 publisher/subscriber/DB/Redis）。config `WorkerConfig` 扩展 heartbeat_interval_seconds/shutdown_timeout_seconds/fetch_idle_sleep_ms + setDefaults + envBoundKeys。docs: operations.md 增 Worker 段（启动依赖/配置/抢任务/执行流程/心跳/metrics/故障排查）+ architecture.md Worker 数据流图。**关键决策（以 eino v0.9.1 真实 API + 0005 schema 为准，spec/design 笔误已在 tasks.md 标注）**：① eino **无** `MessageEvent`/`ThinkingEvent` 等细分类型（spec 7.1 笔误），只有单一 `AgentEvent` 靠 Output/Action/Err 字段区分——`eventConverter` 按真实字段映射；② `runner.Run(ctx,[]*schema.Message,opts...)` 非 spec 的 `Run(ctx,input.Messages)`，`Resume(ctx,checkPointID)` 非 `Resume(ctx,thread_id)`，pheromoneai 用 `WithCheckPointID(thread_id)` checkpoint id=thread_id；③ `AsyncIterator.Next()` 返回 `(T,bool)` 非 `(T,error)`，`NewAsyncIteratorPair` 构造；④ 模型重试用 eino 内置 `ModelRetryConfig`（MaxRetries=3 退避 500ms/1s/2s，4xx 不重试）非 spec 手写 wrapper；`ModelFailoverConfig` 暂未接（**agents 表无 `fallback_model_name` 列**，spec 9.2 笔误，待该列落地）；⑤ checkpoints.data 用 **bytea** 非 design 的 jsonb（gob 二进制）；⑥ run_events 批量用 pgx `CopyFrom` 非 sqlc 多 VALUES；⑦ eino 版本 v0.9.1（研究阶段报的 v0.9.10 不存在于 module proxy），eino-ext openai v0.1.13/claude v0.1.20/qwen v0.1.9。单测（pool 信号量并发+ctx 退出+fetch 错误重试、runner success/not_published/sandbox 例外/model_load_fail/cancel、events 映射 token/thinking/tool_call/tool_result/interrupt/error+seq、heartbeat 定时+失败重试+ctx 退出、cancel 信号→ctx 取消/订阅失败优雅、id HOSTNAME/兜底/进程级稳定、model LoadEinoModel not_found/disabled/not_registered/plaintext_key/cache_hit/invalidate、einotool Info/success/error 包装 is_error/非法 JSON/空参数、checkpoint 满足 adk.CheckPointStore 编译时断言）+ testcontainers PG+Redis 集成（worker store FetchAndLock 抢任务+ErrNoTask、同 thread 互斥、跨 thread 并发、并发 4 worker 无重复领取、UpdateRunStatus 防覆盖 0 行、BatchHeartbeat、CancelRunningRun 幂等、BatchInsertRunEvents 3 条、checkpoint Set/Get 往返/上覆盖/隔离、端到端 pool+runner+真 streambridge+scripted agent 抢 pending→推 token→runs success+run_events 落库+Redis stream 有事件、cancel PubSub→cancelled+CancelRunningRun 兜底）。lint 0（gocyclo<15/errorlint errors.Is/gosec G115 `clampInt32` 钳制/nilerr `//nolint:nilerr` 标注故意/staticcheck/goimports），openspec 13 added 无冲突，已 archive。剩余 Phase 6：add-gateway-sse-and-sandbox（串行第三，**M4 MVP 验收点**——SSE 端点真实实现替换占位+沙盒+join+Last-Event-ID 重连，至此端到端跑通"沙盒第一个 Agent 对话"）。

**Phase 6（执行引擎）进度 3/3 ✅ 完成（M4 MVP 里程碑达成）。** `add-gateway-sse-and-sandbox` 落地 SSE 出口 + 沙盒 + join：`internal/gateway/sse/handler.go`（新包）`ServeSSE(c, StreamConfig{Subscriber,RunID,LastEventID,HeartbeatGap,InitialFrame})` 三端点共用——Subscribe **先于写 SSE 头**（ErrEventLogExpired 同步返回不升级）→写 SSE 头（text/event-stream+no-cache+keep-alive+X-Accel-Buffering:no）→`flushWriter` 包装 c.Writer（每 Write 自动 Flush，非 Flusher panic）→InitialFrame（pending）→15s heartbeat ticker→select 循环（ctx.Done/channel 事件 FormatSSEFrame+flush/ticker HeartbeatFrame/channel 关闭退出）+`IsEventLogExpired` helper。**streambridge 新增 `ErrEventLogExpired` sentinel**——`Subscribe` 非空 lastEventID 时先 `EXISTS streamKey`（Redis）/ 查 runs map（memory），key 不存在→`nil, ErrEventLogExpired`（同步不创建订阅）；空 lastEventID 永不触发（从 0-0 起读）；Redis 探测 error 当 transient 不报过期（避误 410 live run）。**重写 externalapi RunStream/RunWait**（URL/状态码/响应头向后兼容）：RunStream 写 runs→pending 帧初始帧→`sse.ServeSSE`（Subscribe lastEventID from `Last-Event-ID` header）→ErrEventLogExpired→410 `event_log_expired` JSON；RunWait 写 runs→`Subscribe(runID,"")` 监听 end 事件→解析 endData（status/output/input_tokens/output_tokens/total_tokens，格式由 worker runner 定）→200 RunResult / waitTimeout 504 run_timeout / ctx 取消。Handler 加 `subscriber streambridge.Subscriber`+`rbacStore rbac.Store`+`heartbeatGap`/`waitTimeout` 字段（移除占位 streamTimeout/pollInterval）。**沙盒端点 `POST /api/agents/:name/sandbox/runs/stream`**（落 externalapi/handler 非 internal/gateway/handler，同 phase5 惯例）：JWT+`RequireAgentRole(admin,write)`，`:name` 经 rbacStore.ResolveAgent 解析（软删→404 agent_not_found，draft/disabled 可调跳过 published 校验），thread_id 强制 `sandbox-` 前缀（不带→400 `sandbox_thread_id_invalid`，不静默修复），未传→`sandbox-{agent_id}-{user_id}-{RandomBase62(8)}`（**非 nanoid，项目用 RandomBase62**），metadata_json source=sandbox/sandbox=true/operator_user_id/client_ip/client_ua（Creator 扩展 `Sandbox`+`OperatorUserID` 字段，Sandbox=true 时 source 默认 sandbox），调 sse.ServeSSE。**join 端点 `GET /api/threads/:tid/runs/:rid/join`**：JWT，run_id 反查 agent_id（`run.Store.GetRunAgentID` 新增，**不 scoped**，sqlc `GetRunAgentID` 查询）→**内联 RBAC**（agent_id 运行时反查不在 URL，不能用 RequireAgentRole 中间件；复制决策树：平台admin 短路→team owner 短路→agent role∈{admin,write,read} 否则 403 agent_role_denied），Last-Event-ID 续传，**不带 InitialFrame**（join 接已有 run，pending 是发起方的）。config 加 `GatewayConfig{SSE{HeartbeatIntervalSeconds(15)/WaitTimeoutSeconds(300)}}`+setDefaults+envBoundKeys+`validateGateway`（heartbeat∈[1,300]/wait∈[1,3600] 零值拒绝）；**gateway.cors 复用 http.gateway.cors 不重复造段**。cmd/gateway 去 `_=subscriber` 装配 subscriber 进 extH + heartbeat/wait 从 config；cmd/admin 装配 subscriber+extH（RBACStore=rbacStore）+`RegisterSandbox`/`RegisterJoin` 挂 JWT 组（admin 复制 streambridge_opts.go）。**8 个落地偏差**（proposal/spec 笔误，以现有代码为准，tasks.md 标注）：① handler 落 externalapi/handler 非 internal/gateway/handler（该目录不存在），sse 是独立通用包；② ErrEventLogExpired 本 change 新增（streambridge 原只有 ErrReconnectExhausted）；③ thread_id 用 RandomBase62(8) 非 nanoid；④ gateway.cors 复用 http.gateway.cors；⑤ run.Store 加 GetRunAgentID（不 scoped）供 join；⑥ join RBAC 内联非中间件；⑦ RunWait 不写 SSE 只监听 end；⑧ 占位测试重写（PendingThenTimeout→PendingThenEventsAndEnd，wait 轮询→PublishEnd）。单测（sse 4 场景转发/心跳/ctx取消/410、stream pending+token+end / 410、wait 终态200/超时504/createErr500、sandbox thread 自动前缀/缺前缀400/带前缀接受/软删404/empty_input、join 已结束重放end/进行中转发/not_found404/非成员403/平台admin旁路/410、memory ErrEventLogExpired 空 vs 非空 lastEventID）+ testcontainers PG+Redis 集成（外部 stream pending+token+end+GET、wait publishEnd→200+total_tokens、cross-agent 404、沙盒 draft Agent 端到端 source=sandbox+metadata.sandbox=true+operator_user_id+token+end、沙盒 thread 缺前缀400、join fresh 重放 end、join 410 过期）。docs: sse.md（SSE 帧格式+Last-Event-ID+410+JS/Python/curl 示例）+ development.md（沙盒调试指南）。lint 0（gocyclo<15/errorlint/goimports/noctx 用 NewRequestWithContext/unused 移除 streamTimeout 字段+setRunStatus+defSandboxRBAC），openspec 6 added 2 modified 无冲突，已 archive。**Phase 6 全部完成（M4：端到端跑通"沙盒第一个 Agent 对话"——沙盒发起→Worker 抢→eino 执行→Redis Stream→Gateway SSE→前端）。** 迁移从 0010 起（本 change 无 migration，复用 0005 runs）。下一步 Phase 7：add-run-cancel-mechanism + add-async-mcp-callback（可并行）。

**Phase 7（跨进程协调）进度 1/2。** `add-run-cancel-mechanism` 落地 run cancel 双通道 + interrupt/rollback 状态机：**streambridge cancel 通道从 Pub/Sub 改 Stream**（`PublishCancel` 改 `XADD run:{rid}:cancel * action interrupt`+`EXPIRE TTL`；`SubscribeCancel`(Redis) 改 `XREAD BLOCK 1000 STREAMS run:{rid}:cancel 0` 从 `0` 起——签名不变改实现；memory backend 保持 fanout）。**cancel handler 落 `internal/agent/externalapi/handler/cancel.go`**（非 proposal 写的 internal/gateway/handler，同 phase5/6 惯例）：`cancelRun(ctx,runID,action)` helper——`MarkRunInterrupted`(WHERE status IN pending,running RETURNING) 0 行→`GetRunStatusByID` 判定 interrupted(幂等 202 不重 XADD)/终态(409)/missing(404)，命中→`PublishCancel` XADD+202；外部 `CancelExternal`（Register 挂 `:id/runs/:run_id/cancel`，Authenticator + `CheckRunOwner` 跨 agent 校验 404）+ 内部 `CancelInternal`（`RegisterCancel` 挂 admin JWT `/api/threads/:tid/runs/:rid/cancel`，run→agent 反查 + 内联 RBAC 复用 join `authorizeRunRead`）。body 可选 action 默认 interrupt，`json.Decoder` 允许空 body（EOF=零值）。**run 包加 `CancelStore` 接口**（独立于读接口 Store：MarkRunInterrupted/GetRunStatusByID/CheckRunOwner）+ 错误码 `invalid_cancel_action`(400)/`run_already_terminated`(409) + `IsTerminalForCancel`(含 timeout)/`ActionInterrupt`/`ActionRollback`/`IsValidCancelAction` 常量；pg.RunStore 同时实现 Store+CancelStore。**worker `cancel_registry.go`**（map[run_id]CancelFunc，RWMutex，Register/Cancel/Unregister，Cancel 不 Unregister 让 Execute defer 处理→双通道幂等）+ `heartbeat.go` `WithCancelFallback(store,registry,metrics)` ticker 内 BatchHeartbeat 后 `ListInterruptedRunsByWorker` 命中→`registry.Cancel`+`cancel_via_heartbeat_total`+1（兜底通道）+ `cancel.go` `NewCancelMonitor` 加 metrics 参数收到信号记 `cancel_via_stream_total`+1（主通道）+ `runner.go` Execute `registry.Register`/`defer Unregister` + `finishRun` 读 `metadata.abort_action`：interrupt→`MarkRunFinalState(cancelled)`（WHERE status='interrupted'，不走 UpdateRunStatus WHERE running 0 行）/rollback→`MarkRunFinalState(failed,"Rolled back by user (rollback API not yet supported)")`+`slog.Warn("rollback_placeholder")`（eino v0.9.1 无 rollback API，占位）+ PublishEnd(cancelled/failed)；无 abort_action 的 ctx cancel（pool shutdown）走原 UpdateRunStatus+CancelRunningRun 兜底。**worker.WorkerStore 加 ListInterruptedRunsByWorker/MarkRunFinalState**。**指标**：`cancel_received_total{source}`(gateway/admin，mount 闭包 `SetCancelRegistry(srv.Registry())` 注入因 registry 构造晚于 handler)+`cancel_via_stream_total`/`cancel_via_heartbeat_total`(worker)。cmd/gateway+admin 各装配 streambridge.Publisher（仅 PublishCancel，加 publisherOptions helper）+ runStore 作 CancelStore；cmd/worker 装配 registry 共享 runner.SetRegistry + heartbeat.WithCancelFallback。**6 个落地偏差**（tasks.md 标注）：① handler 落 externalapi/handler 非 internal/gateway/handler；② SubscribeCancel XREAD 从 `0` 非 spec Scenario 的 `$`（design 持久性意图为准，`$` 在 XADD 先于 XREAD 时丢信号）；③ rollback placeholder（eino 无 rollback API）；④ cancel 指标 received 落 gateway/admin via_* 落 worker；⑤ CancelRegistry 单进程 worker 包，主通道仍走 streambridge.SubscribeCancel 抽象不直接 import go-redis；⑥ runs_cancel.sql 用 sqlc.arg 命名 + run.CancelStore 独立接口。单测（cancel_registry Register/Cancel/Unregister/并发、heartbeat 兜底命中/禁用/scan 错误重试、runner abort_action interrupt→cancelled/rollback→failed placeholder、cancel handler 12 场景 202/幂等/409/400/404 跨agent/内部 read-role/非成员 403/发布失败仍 202）+ testcontainers PG+Redis 集成（外部 running→202+interrupted+cancel Stream 1 entry、幂等重 cancel 不重 XADD、终态 409、跨 agent 404 不改状态、内部 read-role→202+interrupted+Stream entry）+ streambridge cancel 集成（PublishCancel XADD action=interrupt+TTL 不碰 event stream/status、SubscribeCancel 收到信号 fire-once+close）。docs: cancel.md（端点/action/状态机/双通道/curl 示例）+ operations.md cancel 指标告警段（兜底比例>10% P2/>30% P1）+ 故障排查 cancel 行改 Stream 语义。lint 0，openspec 7 added 无冲突，已 archive。剩余 Phase 7：add-async-mcp-callback（ref_token JWT + inject run + 重复回调去重 + wait 同步）。

**Phase 7（跨进程协调）进度 2/2 ✅ 完成。** `add-async-mcp-callback` 落地异步 MCP 回调注入：`internal/agent/callback`（新包；ref_token.go `RefClaims`(embed jwt.RegisteredClaims + Type/ThreadID/RunID/ToolCallID/MCPServer/ToolName)+`RefTokenSigner`(NewRefTokenSigner(crypto.SignerConfig)/Sign HS256+iss/aud/exp+Type=ClaimRefToken/Parse HS256-only+keyfunc 双检+拒 Type!=ClaimRefToken，复用 crypto.ErrInvalidToken+ClaimRefToken，**独立 claims 结构**因 crypto.Signer.Parse 硬编码 *Claims)+`ErrRefTokenExpired` sentinel(Parse 检测 jwt.ErrTokenExpired wrap 进 ErrInvalidToken 让 handler errors.Is 区分 expired vs invalid)+`RefTokenTTL=24h`；external_event.go `BuildExternalEventMessage(toolCallID,toolName,mcpServer,resultJSON)` 返回 `run.Message{Role:"system",Content:<external_event XML tag>}`）。**run 包加 `CallbackStore` 接口**（独立写接口同 CancelStore 模式：FindRunByToolCallID(threadID,toolCallID,statuses)/InsertInjectRun(InjectRunInput)/GetInjectRunStatus）+ `InjectRunInput`/`CallbackRunRef`/`InjectRunStatus` 类型 + 6 错误码 ref_token_invalid(401)/ref_token_expired(401)/ref_token_mismatch(400)/callback_already_inflight(409)/callback_target_thread_not_found(404)/callback_wait_timeout(504)；creator.go 加 `CreateInjectRun`(复用 idGen `run-`+RandomBase62(12)+`WithCallbackStore` option)。**callback handler 落 `internal/agent/externalapi/handler/callback.go`**（同 cancel.go 包+Handler struct，非 proposal 写的 internal/gateway/handler——该目录不存在）：`HandleMCPCallback` 拆 verifyCallback(验签+路径一致性)/dedupCallback(inflight 409 / already_processed 200)/insertInjectRun(读 body+build external_event+CreateInjectRun priority=10) 三 helper 降 gocyclo + `waitForInjectRun`(200ms 轮询最多 60s，终态→200+output/超时→504 不取消) + `RegisterCallback`(挂 `/api/v1/callbacks/mcp/:thread_id/:run_id` **bare group 不挂 Authenticator**，限流 TODO 占位) + `SetCallbackRegistry`(mount 闭包注入 metrics)。4 指标 callback_received_total{mcp_server,tool_name,outcome}/callback_invalid_total{reason}/callback_duplicate_total{mcp_server}/inject_run_latency_seconds{mcp_server}。**migration 0011**（tasks 假设 0005 提供 GIN 索引实际只有 COMMENT）：① `ix_runs_metadata_tool_call` GIN 索引；② `uq_runs_thread_tool_call` **部分唯一表达式索引** `(thread_id, metadata_json->>'tool_call_id') WHERE metadata_json?'tool_call_id'` 兜底双 gateway 副本并发收同一 callback 竞态（InsertInjectRun 捕获 23505→ErrCallbackAlreadyInflight）。runs_callback.sql（FindRunByToolCallID 用 `sqlc.arg('tool_call_id')::text` 让 sqlc 推 string 非 bytea / InsertInjectRun source='api' status='pending' priority=$priority / GetInjectRunStatus）+ sqlc 生成 + run_store.go 加 3 方法（pg.RunStore 同时实现 Store+CancelStore+CallbackStore）。**Worker B2 范围**（`internal/worker/mcp_callback.go`）：纯工具函数 BuildCallbackURL(模板+URL-encode+空 base→errCallbackBaseURLNotConfigured)/InjectCallbackArg(副本加 key 默认 callback_url)/SignRefToken/MCPCallbackContext/PrepareMCPCallback + runner `SetCallbackConfig(signer,baseURL)` hook + buildTools TODO 注释。config WorkerConfig 加 `CallbackBaseURL`(envBoundKeys，空 WARN 不阻塞)。cmd/gateway mount 闭包加 SetCallbackRegistry+RegisterCallback(bare group)+refTokenSigner 从 cfg.JWT 构造+Creator WithCallbackStore；cmd/worker 从 cfg.JWT.Secret 构造 signer+SetCallbackConfig+空 base_url WARN。**10 个落地偏差**（tasks.md 标注）：① handler 落 externalapi/handler 非 internal/gateway/handler（不存在），路由在 cmd/gateway mount 闭包非 internal/gateway/server.go；② source 值 tasks 写 `external_event` 实为 **metadata_json.source**（design line 80 确认），runs.source='api'（CHECK 无 external_event，**无 CHECK migration**）；③ **MCP scope B2**（非 B1 完整 eino MCP client）——当前锁定 eino-ext commit **不含** components/tool/mcp 包（只有 mcp.md 教程指向更新版本）+ mark3labs/mcp-go 未引入，B1 需升 eino-ext 联动 model 三子包版本破坏 phase6 锁定，MCP client runtime 作独立后续 change，Gateway 端到端是真正交付物 testcontainers 模拟 callback POST 覆盖；④ 列名 input 非 input_json、assistant_id 非 agent_id；⑤ run_id 用 RandomBase62(12) 非 nanoid；⑥ migration 0011 新加 GIN+部分唯一索引（非 tasks 假设的 0005 已提供）；⑦ 限流 v0.1 占位 Phase 8 接入；⑧ 路由仅 gateway 不挂 admin（ARCHITECTURE §2 admin 表无 callback 行）；⑨ tool_call_id 由 Worker 预生成（eino 框架分配工具层拿不到）；⑩ 文档落 docs/callbacks.md+docs/mcp-async-callback.md（平铺惯例非 docs/api/ 子目录）。单测（ref_token sign→parse/过期分类/篡改/alg-none/错 secret/错 iss/错 Type/空 secret/不泄露 secret、external_event 完整/空 body/嵌套 JSON、mcp_callback URL 模板/末尾斜杠/空 base/InjectCallbackArg 默认名+nil args/SignRefToken 往返/PrepareMCPCallback、callback handler 9 场景 valid 202+priority=10+metadata/过期 401/篡改 401/mismatch 400/inflight 409/already_processed 200/target not found 404/wait success 200/wait timeout 504）+ testcontainers PG+Redis 集成（valid→202+inject run priority=10+metadata.source=external_event+input 含 external_event tag+callback_run_id、去重 202→409 恰一行、already_processed 200 无新行、wait=true 并发模拟 worker 完成→200+output、wait=true 超时→504+inject 行仍 pending、mismatch 400、target not found 404、**并发去重两副本同 ref_token 恰一 202 一 409 验证唯一索引**）。lint 0（gocyclo<15 拆 3 helper/errorlint errors.Is/revive context-as-argument ctx 第一参数/unused 删 callbackReqError/goimports），openspec 9 added 无冲突（cancel archive 未加同名标题），已 archive。docs: callbacks.md（端点+ref_token 格式+6 错误码+wait+去重+inject run 字段+external_event 格式+指标+curl）+ mcp-async-callback.md（MCP server 端约定：触发条件/职责/回调时机/重复去重/响应码速查/安全）。**Phase 7 全部完成（M5 部分：A2A 调用通待 Phase 8；异步 MCP 回调链路通）。** 下一步 Phase 8：add-a2a-protocol / add-memory-system / add-eval-system（可并行）+ add-rate-limit-quota（最后）。迁移从 0012 起。


**Phase 9（前端）进度 1/3。** `add-web-auth-and-team-pages` 落地登录后第一批页面（**Phase 9 唯一可独立执行项**——仅依赖已落地的 Phase 3-4 后端；9.2/9.3 被 Phase 8 阻塞）。页面：`pages/Login`（重写：GitHub OIDC 按钮+已登录跳 /teams+开发态 JWT 直填）、`pages/AuthCallback`（?token→setJWT→/api/auth/me→/api/onboarding 决定跳 /teams 或 /onboarding）、`pages/Onboarding`（创建 Team/等待邀请 两选项卡+已加入刷新）、`pages/Teams/index`（TeamList，ProList 卡片+创建 Team 按钮）、`pages/Teams/TeamDetail`（4 Tab：Agent/成员/模型/设置，按 role 隐藏——成员模型 owner/admin、设置仅 owner）、`pages/Teams/TeamMembers`（ProTable 成员管理：owner 改角色/移除，admin 添加/移除）、`pages/Teams/TeamModels`（ProTable 模型管理+AddModelForm Drawer）、`pages/Teams/TeamSettings`（owner 编辑/删除 Team）、`pages/admin/AdminTeams`（平台 Admin 跨 Team+指派 Owner）。组件：`components/team/{TeamCard,CreateTeamModal,AddMemberModal,AddModelForm,constants}`、`components/agent/AgentCard`（状态徽章 draft 灰/published 绿/disabled 黄/archived 紫灰 + 可见性 Tag + 今日调用占位）。服务端态：`services/api/{team,teamMember,teamModel,onboarding,admin,agent}.ts`（TanStack Query useQuery/useMutation + 写操作 invalidateQueries；client.ts 薄封装 Umi request）。**typings.d.ts 按后端真实 DTO 对齐**（修正骨架笔误）：TeamResponse 是 `avatar`（非 avatar_url）、无 slug/visibility、**有 role**；补 Member/TeamModel/Onboarding/AgentList/CreateTeamRequest/CreateModelRequest/UpdateModelRequest 等类型。路由 `config/routes.ts` 8 条；access 用骨架已确立的 `canPlatformAdmin`（非 spec 示例的 `platform_admin`）；Team 角色动态判断在组件内 `useTeamDetail().role`（spec 明确不通过全局 access function）。文案 `locales/zh-CN.ts` 集中常量（不引 i18n 库）。mock `mock/teams.ts`（开发态无后端可跑）。docs: `docs/web/{development,i18n}.md`。**测试基础设施修复（vitest，9.2/9.3 复用）**：① `vitest.setup.ts` 加 matchMedia + ResizeObserver polyfill（antd responsiveObserver + pro-components rc-resize-observer 依赖，jsdom 不带）；② `vitest.config.ts` `resolve.mainFields:['module','main']`+`conditions:['import','module','default']` 让 pro-components 走 ESM `es/` 入口（包 "type":"module" 但 lib/ 是 CJS，默认走 main 报 require/exports not defined）+ `server.deps.inline` 加 pro-components；③ macOS 大小写不敏感：routes.ts component 路径统一大写 `./Teams/...`（与 git 记录的目录名一致，否则 .umi 用小写、源码 import 用大写 → TS1261）；④ ModalForm/Drawer 渲染到 document.body portal，测试用 `document.body.querySelectorAll`/`screen` 非 `container`。单测（TeamCard 各 role 渲染/操作下拉/点击跳转、AgentCard 4 状态切换/点击跳转、CreateTeamModal 字段渲染、TeamList 页集成 mock hook 渲染卡片+统计）32 测试全过。typecheck ✅ / lint ✅ / test 32/32 ✅ / build ✅ / openspec validate ✅。**落地偏差**：17.2 用 vi.mock service hooks 替代 msw（项目未引入 msw，等价覆盖"模拟 API 测页面集成"意图）；18.1 Playwright 未引入（v0.1 用单元+组件集成测试覆盖，留待后续 proposal）。已 archive（13 added 合入 web-frontend spec）。



**Phase 8（高级能力）进度 4/4 ✅ 完成。** `add-a2a-protocol` 落地 Agent 间发现与调用协议：`internal/a2a`（card.go `AgentCard`+`BuildAgentCard`/`MaybeRebuildAgentCard`（失败 WARN 不阻塞）+ `SkillRef`/`CardStore`/`CardEndpointStore`；service_token.go `ServiceTokenSigner` 复用 crypto.Signer（Claims 已含 AgentID/TeamID/Type，ClaimService 常量已预留）HS256+Type=ClaimService 校验+`VerifyToken` 适配+`ErrServiceTokenExpired` sentinel；external_event.go `BuildA2AResultMessage` 构造 `<external_event type="a2a_result">`；gateway_client.go `A2AGateway` 接口+`SendTaskRequest/Response`+`ErrWaitTimeout`；gateway_client_impl.go `GatewayClient` 生产实现（HTTP `/a2a/*`+X-Service-Token + Redis SUBSCRIBE `run:{tid}:status` 先查兜底防漏+`statusWait` 可注入）；context.go `WithCaller/WithServiceToken/WithCallerRunID` ctx 注入；metrics.go 5 指标 a2a_tasks_total/a2a_task_duration_seconds/a2a_call_latency_seconds/a2a_discover_calls_total/a2a_session_active + noopMetrics；store.go DTO+7 错误码 agent_not_visible/a2a_target_disabled/a2a_target_not_found/a2a_session_not_found/a2a_timeout/service_token_invalid/service_token_expired + `ServiceTokenHTTPError` 映射+`A2ATimeoutError`）、`internal/a2a/tools`（discover.go `discover_agents` plugin.Tool 从 ctx 取 caller+可见性过滤+metric；call.go `a2a_call` plugin.Tool 同步 send→先查→SUBSCRIBE→get+超时 cancel+`A2ATimeoutError`/异步立返）、`internal/a2a/handler`（auth.go `A2AAuth` 中间件 ServiceToken→Bearer/HMAC→JWT 四选一+ctx 写 caller；handler.go `Handler`+`Register` 挂 /a2a/* + /agents/:agent_id/.well-known/agent-card.json + `callerCanSeeAgent` public/private+RBAC + `SetMetrics`；tasks.go `SendTask`(拆 `resolveA2ATarget`/`resolveSession` 降 gocyclo)+`GetTask`+`CancelTask`+`cancelRun` 复用 run.CancelStore+publisher.PublishCancel）。**streambridge.Publisher 加 `PublishStatus`**（PUBLISH `run:{rid}:status` 具体终态）+ MemoryBackend.PublishStatus/SubscribeStatus + Worker finishRun 所有终态调 PublishStatus。**Worker 异步回调**：runner `maybeA2ACallback`（a2a_wait_mode=false+caller_run_id!=null → FindCallerRun 查 caller thread → `BuildA2AResultMessage` → CreateInjectRun priority=10 metadata.source=a2a_callback）+ `SetA2ACallback` hook。**Worker 注入 a2a tools**：runner `SetA2AConfig`(agentStore+GatewayClient+ServiceTokenSigner+metrics)+buildTools 始终注入 a2a_call/discover_agents（不在 ToolGroup 不可关闭，经 plugin.NewEinoTool adapter）+Execute 签发 service token 注入 runCtx（WithCaller/WithServiceToken/WithCallerRunID，eino 透传 ctx）。**agent handler 加 `CardRebuilder` 接口**（publish/PATCH name|desc|visibility 触发，tool_groups 不触发）+ `patchTouchesCard` helper。**run.Creator 加 `NewRunID`**（a2a tasks/send 用，a2a run 走 CreateA2ARun 带 caller 列）。**worker.Run 加 A2A 字段**（CallerAgentID/CallerRunID/A2ASessionID/A2AWaitMode *string/*bool）+ runToTask 映射。**config GatewayConfig 加 BaseURL**。**crypto.Signer.Parse 错误改 `%w` 保留 jwt.ErrTokenExpired 链**（让 ServiceTokenSigner 区分 expired/invalid，auth middleware 不受影响只看 err!=nil）。**a2a.sql**（DiscoverAgents 可见性过滤+排除自己+skill/keyword+LIMIT 50；UpdateAgentCard；GetAgentForCard；CreateA2ARun 带 caller 列 source='a2a'；GetA2ATask scoped by caller；FindCallerRun；FindA2ASession）+ sqlc 生成 + pg/a2a_store.go（AgentStore 实现 CardStore/CardEndpointStore/DiscoverStore + RunStore 实现 A2ARunStore）。cmd/gateway 装配 a2a handler（agentStore+runStore+publisher+rbacStore+ServiceTokenSigner+JWT+Authenticator+metrics）挂 /a2a/* +.well-known；cmd/worker 装配 GatewayClient+SetA2AConfig+SetA2ACallback（a2aRunStore 作 A2ARunStore+CallbackStore+Creator）；cmd/admin 装配 cardRebuilder（适配 MaybeRebuildAgentCard+UpdateAgentCard）。**3 个关键决策（与用户确认）**：① a2a_call 同步等待用「新增 PublishStatus + a2a_call 直连 Redis SUBSCRIBE」（严格按 spec 7.1，先查 status 兜底防漏）；② a2a_call 走 HTTP 调 Gateway /a2a/tasks/send（带 X-Service-Token，完整 A2A 协议对外可用）；③ Worker 所有终态都 PUBLISH run:status（统一唤醒）。**落点偏差**（proposal 写 internal/gateway/handler 但不存在）：A2A handler 落 internal/a2a/handler（新建，同 internal/{domain}/handler 惯例），路由挂 cmd/gateway mount 闭包。无新 migration（schema 全在 0004 agents.agent_card/0005 runs.caller_agent_id/caller_run_id/a2a_session_id/a2a_wait_mode+索引已建）。单测（service_token sign/verify/过期/篡改/错type/空secret、card 完整字段/无skill/agent缺失/MaybeRebuild失败不阻塞、discover 传caller/无caller/store错误、a2a_call sync成功/超时cancel/异步立返/failed状态、gateway_client send/get/cancel/非2xx/先查终态/超时/注入、handler auth svc_token/过期/无凭证+send public/private拒绝/disabled/缺字段/软删+get成功/越权404、streambridge PublishStatus 唤醒/已终态）+ testcontainers PG+Redis 集成（publish 写 agent_card+URL+visibility/protocolVersion、.well-known public 读/private 跨 Team 403、discover 可见性过滤同Team+public/隐藏跨Team private、send 创建 run 带 caller_agent_id+a2a_wait_mode+session 前缀、send private 跨 Team 403、get scoped by caller 越权 404、cancel 202）。lint 0（gocyclo 拆 resolveA2ATarget/resolveSession/pollTerminal/pollUntilTimeout、errorlint errors.Is、errcheck `_=`、noctx NewRequestWithContext、goimports、staticcheck SA9003 改 `_=`）。openspec 10 added 无冲突，已 archive。docs: a2a-guide.md（调用模式/同步异步选择/session 复用/Service Token/错误码/指标）+ api-a2a.md（5 端点 spec+鉴权四选一+external_event 格式）。

**Phase 8（高级能力）进度 2/4（memory）。** `add-memory-system` 落地跨会话记忆第二层（eino Checkpoint 是第一层，Phase 6 已落）：`internal/memory`（store.go `Store` 接口 consumer-side + `Memory` 领域类型无 embedding + 6 个 ContextType 常量 + FactType；queue.go `Queue` 接口 + `RedisQueue` ZADD 防抖合并/ZRangeArgs+ZREM 原子认领/Size；middleware.go `Middleware.OnRunEnd` pheromoneai-owned hook 非 eino callback——过滤 user+assistant+截断 10条/5000字 + SET memory:ctx:* EX ttl + ZADD，跳过 sandbox/eval-/uid 空；extractor.go `Extractor.RunLoop` ticker base+jitter + `extractAndStore` 拆 loadContext/buildExtractionPrompt/callLLM/persist/cleanup 降 gocyclo + 三态 skipped/failed/success metrics + 失败不重试不重入队；extractor_eino.go `einoLLM` 包装 model.BaseChatModel.Generate + parseExtractionJSON 容忍 ```json fence；retriever.go `Retrieve` errgroup 并行 context全量+keyword+vector → RRFFuse → confidence×RecencyWeight 加权 → top-K + Embedder error 降级仅 context + `RenderPrompt` 渲染 ## Memory 段；dedup.go RRFFuse/RecencyWeight/DeduplicateByVectorSimilarity 纯函数 + cosineSimilarity；embedding.go `Embedder` 接口(返回 []float32 非 eino [][]float64) + `WithCache` Redis embed:{md5} TTL 7d best-effort + `ContentMD5`；embeddings/{http,openai,bge_m3}.go 直连 OpenAI 兼容 /v1/embeddings HTTP（不依赖 eino-ext EmbeddingClient 的 callback ctx）float64→float32 + BGE-M3 无 auth；metrics.go 6 指标 nil-safe 复用 probe.Registry 去掉 agent_id 高基数标签；handler/ GET/DELETE/POST-extract 挂 admin JWT 组 rbacStore.ResolveAgent 解析 :name）、`internal/store/pg/memory_store.go`（`var _ memory.Store` + pgvector.NewVector 构造 + toMemories 去 embedding）+ `memories.sql` 8 查询（UpsertContext content_md5='context'/UpsertFact ON CONFLICT GREATEST(confidence)+COALESCE(embedding)/UpdateFactConfidence/SelectRecentMemories/SelectContext memory_type!='fact'/SearchFactsKeyword to_tsvector+plainto_tsquery+ts_rank/SearchFactsVector `<=>`/DeleteMemoriesByUserAgent）+ sqlc 生成（**首个 pgvector 读取查询**，pgvector-go v0.4.0 + sqlc.yaml override 已就绪）、`internal/worker/runner.go` 加 `memoryRetriever`/`memoryMiddleware` 字段 + `SetMemoryDeps` + Execute step4.5 `injectMemory`（retriever 注入 SOUL 局部副本，sandbox/eval-/uid 空 跳过，error 降级）+ `finishRun`→`enqueueMemory` helper（success + 非 sandbox/eval + uid 非空 才调 OnRunEnd，拆出降 gocyclo）+ `extractUID`/`isEvalThread`/`firstUserMessage`/`decodeInputToMemory` helper。**migration 0013**（plan 原说无 migration，实际必须；合并时从 0012 改 0013 避让 eval 的 0012）：0004 的 `chk_am_memory_type` CHECK 只允许 preference/knowledge/context/behavior/goal/fact/identity，与 spec 的 6 个 context 类型（work_context 等）冲突 → 0013 放宽 CHECK 允许两套并存。config `MemoryConfig`(Enabled/DebounceSeconds/PollIntervalBase+Jitter/ContextTTL/MaxFacts/InjectionEnabled/MaxInjectionTokens/ExtractionModel + Retrieval{Backend/TopK/EmbeddingProvider/Model/Dimensions/APIKey/BaseURL/RRFK} + FactRetention) + `validateMemory`（仅 worker+Enabled：context_ttl>debounce else exit2 + embedding_dimensions==1536 schema 锁定）+ envBoundKeys 含 embedding_api_key。cmd/worker 装配 embedder(WithCache)+queue+metrics+retriever+middleware+runner.SetMemoryDeps+extractor.RunLoop（extraction_model 空 WARN 不启提取仅入队）；cmd/admin 装配 memoryStore+memQueue(Enabled 时)+memoryHandler.Register(protected,rbacMW)。**8 个落地偏差**（tasks.md 标注）：① MemoryMiddleware 是 pheromoneai-owned hook 非 eino callback.Handler（adk.Runner.Run 返回 AsyncIterator 无注入点，同 SetCallbackConfig 模式）；② handler 落 internal/memory/handler 非 internal/gateway/handler（不存在）；③ eval-skip 用 thread_id 前缀 eval-（spec 原文）非 metadata.eval=true（跨 worktree 契约）；④ retriever 注入点 step4 后 step5 前；⑤ OpenAI/BGE-M3 直连 HTTP 非 eino-ext EmbeddingClient；⑥ 降级 local-timer ❌ deferred v0.2（UNIQUE+重入队保证正确性）；⑦ 指标去 agent_id 高基数标签；⑧ session 冻结 v0.1 简化每 run retrieve（无 mem_snapshot 缓存）。单测（queue parseMember、dedup RRF/recency/cosine 表驱动、embedding dispatch/ContentMD5、retriever 并行/RRF/降级/空query、middleware buildDialogue 过滤/截断/eval、extractor parseUpdateExisting/parseExtractionJSON 含 fence/buildPrompt、handler GET无embedding/missing_uid/404/DELETE审计/extract score=now/503、runner 6 场景 success入队/failed不调/sandbox/eval/无uid/降级）+ testcontainers PG(pgvector) + Redis 集成（memory_store UpsertContext幂等/UpsertFact md5去重GREATEST/SearchFactsVector `<=>`最近邻/SearchFactsKeyword/Delete、queue ZADD合并/4 Pod并发ZREM无重叠/batchSize、middleware SET+ZADD+跳过矩阵、extractor happy/skip-empty/llm-invalid/update_existing合并/RunLoop退出、**e2e 完整链路 run1入队→提取写pg→run2向量检索命中**、embedding缓存命中跳provider）。lint 0（gocyclo<15 拆 enqueueMemory/errorlint errors.Is/goimports/gosec G501/G401 md5 去重用途 nolint/nilerr 降级 nolint/noctx NewRequestWithContext/revive context_/staticcheck SA9003空分支+SA1019 ZRangeArgs/errcheck resp.Body.Close+processTick/unused noopMetrics），openspec 10 added 1 modified（三层去重 ADDED→MODIFIED 避主 spec 同名冲突），已 archive。docs: memory-internals.md（架构+防抖+三层去重+RRF+配置+指标）+ api/memory.md（管理 API GET/DELETE/extract+隔离边界）。

**Phase 8（高级能力）进度 4/4 ✅ 完成。** `add-rate-limit-quota` 落地 4 维度配额限流 + Token 预占核账：`internal/ratelimit`（caller_resolver.go `ResolveCaller` 优先级 token:<id>→user:<id>→agent:<id>，读 `credentials.CtxAPITokenID`/`httpserver.CtxUserID`/`a2ahandler.CtxA2ACallerAgentID`；redis_counter.go `RedisCounter` 4 维度 INCR+TTL/EXPIREAT 窗口边界 day/week/month UTC + `RedisCmds` 接口单测 fake+集成真 Redis + TopCallers SCAN+callerFromDailyKey 解析；middleware.go `QuotaMiddleware` RPM→user daily→user hourly→token 预占顺序 + `quotaCheck` 拆 4 helper 降 gocyclo + 软限 c.Set warn + Redis fail-open + 30s LRU `QuotaCache` + X-RateLimit-* 响应头 + 5 错误码 rpm/user_quota/tokens/caller_unknown/quota_exceeded；quota_store.go `QuotaStore`+`HistoryStore` 接口+`QuotaConfig`+`DefaultQuotaConfig`+`Metrics` noop + `PromMetrics` 5 指标 breach_total/tokens_used/rpm_current/check_duration/redis_errors_total 拆 NewPromMetrics+Register；token_reconciler.go `Reconciler` success delta 修正/failed 全回滚/sandbox+eval 跳过/无 preallocated 跳过 + `HasQuotaWarn`/`QuotaWarnDimensions`；callback_ip.go `CallbackIPMiddleware` 固定 60/min/IP）、`internal/ratelimit/handler`（admin quota CRUD GET/PUT/DELETE /api/agents/:name/quota + GET usage Redis top callers + GET history runs 聚合排除 sandbox/eval，RequireAgentRole read/admin，resolveAgentID 复用 rbacStore.ResolveAgent）、`internal/store/pg/quota_store.go`（`QuotaStore` 实现 ratelimit.QuotaStore+HistoryStore，Get 无行→DefaultQuotaConfig，Upsert 空窗口→month 兜底 CHECK，int32↔int64 转换）+ sqlc agent_quotas.sql（Get/Upsert ON CONFLICT/Delete/QuotaHistory date_trunc+IS DISTINCT FROM 排除 sandbox/eval）。**credentials.Authenticator 加写 `CtxAPITokenID`**（Bearer 写 token_id/HMAC 空串，让 QuotaMiddleware 做 per-token 隔离 design §103，侵入 phase5 加一个 ctx key）。**run.CreateRunInput 加 4 quota 字段 + `WithQuota` 链式方法 + metadataJSON 加 4 JSON 字段**（token_preallocated/quota_window/caller_id/quota_warn_dimensions），externalapi handler RunStream/RunWait 调 `quotaFields(c)` 从 gin ctx 读 QuotaMiddleware 设的值注入 runs.metadata。**worker.Runner 加 `quotaReconciler` 字段+`SetReconciler`+`quotaReconciler` 消费侧接口**（finishRun 末尾调 Reconcile + `appendQuotaWarnEvent` BatchInsertRunEvents 前加 quota_warn event）。**externalapi handler.Register/RegisterCallback 加 middleware 参数**（quotaMW/ipMW，nil=passthrough）。**config GatewayConfig 加 `RateLimit`**（enabled/default_input_token_estimate/min/max/quota_cache_ttl_seconds/callback_ip_rpm_limit）+ setDefaults。cmd/gateway 装配 QuotaCache+RedisCounter+PromMetrics（mount 内 Register srv.Registry）+QuotaMiddleware+CallbackIPMiddleware；cmd/admin 装配 quotaHandler 挂 protected 组；cmd/worker 装配 Reconciler+SetReconciler。**15 个落地偏差**（tasks.md §18 标注，以现有代码/schema 为准）：① ctx key 名对齐现有常量（非 tasks 写的 api_token_id/user_id/caller_agent_id）；② Authenticator 加写 CtxAPITokenID（design §103 per-token 隔离需 token_id，phase5 未暴露）；③ handler 落 internal/ratelimit/handler（非 internal/gateway/handler 不存在）；④ agent_quotas 4 维度都是列非 JSONB（0004 schema）；⑤ QuotaStore+HistoryStore 接口在 ratelimit 包定义避 worker↔ratelimit 循环；⑥ RedisCounter 用 RedisCmds 接口单测 fake；⑦ ResolveCaller 接 *gin.Context 非 c.Request.Context()（gin.Set 值不在 stdlib ctx）；⑧ 无新 migration（schema 全在 0004+0005）；⑨ token_preallocated 经 CreateRunInput.WithQuota 注入；⑩ 软限 run_event payload 只放 dimensions（middleware 未存 limit/observed）；⑪ gocyclo 拆 quotaCheck 4 helper；⑫ gosec G101 ctx key 常量 nolint；⑬ callback IP 限流落 CallbackIPMiddleware；⑭ PromMetrics 拆 Register（mount 闭包注册）；⑮ Register/RegisterCallback 签名加 middleware 参数。无新 migration。单测（caller_resolver 5+redis_counter 11+windowBoundary 6+quota_cache 4+middleware 10+reconciler 11+callback_ip 4+handler 9+worker quota_reconcile 5）全过 + testcontainers PG+Redis 集成（QuotaStoreCRUD 往返+window 兜底、QuotaHistory 排除 sandbox/eval、RedisCounter 真 Redis INCR/TopCallers、Middleware RPM breach 3rd 429、TokenPreallocated 传播 Redis INCR 验证）+ lint 0（gocyclo<15 拆 quotaCheck、errorlint errors.Is redis.Nil、gosec G101 nolint、noctx NewRequestWithContext、goimports、staticcheck SA1029 删 string-key ctx test）+ openspec validate --strict 通过 + 已 archive（11 added 无冲突）。docs: quota-design.md（4 维度+预占核账+软限+fail-open+cache）+ api/quota.md（5 端点+错误码+curl 示例）。**Phase 8 全部完成（M5 达成：A2A 调用通+异步回调链路通+评估面板+跨会话记忆+配额限流）**。迁移从 0014 起（本 change 无 migration，memory 占 0013）。

**Phase 9（前端）进度 2/3（9.2）。** `add-web-agent-detail-tabs` 落地 Agent 详情页 6 Tab + 创建向导 + 沙盒 SSE 聊天 + 凭证管理 + run 历史：`web/src/pages/agents/AgentNew.tsx`（4 步 StepsForm 创建向导：基本信息/SOUL.md/模型与能力/完成，保存草稿跳 /config、保存并发布弹凭证跳 /api）、`AgentDetail.tsx`（ProTabs 6 Tab + RBAC 隐藏按 current_user_role + URL 同步 /agents/:name/{tab} + 刷新保持 + 无权限 Tab 跳首项 + header 按钮 按 status 显隐发布/停用/归档）、`tabs/{Config,Test,Api,Logs,Eval,Settings}Tab.tsx`（Config: ProForm 6 分组基本信息/SOUL/模型/推理参数/能力/子代理/extra_config + 保存/保存并发布；Test: ChatWindow 沙盒聊天 + Banner + State 抽屉占位；Api: CredentialPanel Bearer+AKSK+curl；Logs: ProTable run 历史 + RunDetailDrawer 三 Tab 事件流/输出/Metadata + 复制到沙盒；Eval: Empty 占位壳跳 /agents/:name/eval/scenarios；Settings: 可见性/配额/危险操作）。组件：`components/agent/{SoulEditor,CapabilitiesSelector,CredentialPanel,OneTimeSecretModal,RunDetailDrawer}.tsx` + `components/chat/{ChatWindow,MessageBubble,ToolCallCard}.tsx`。hooks：`useSSE.ts` 扩展具名事件支持（`events?: string[]` 用 addEventListener 订阅 event:token/thinking/... 具名帧包装成 {event,data,id}，向后兼容 onmessage）+ `useAgentEvents.ts`（fetch+ReadableStream+TextDecoder 解析 SSE 帧，POST+Authorization header，sendMessage/cancel/reset + 消息归并状态机 idle→sending→receiving→completed）。services/api：`agent.ts` 扩展（useAgent/useCreateAgent/useUpdateAgent/usePublishAgent/useDisableAgent/useArchiveAgent/useRestoreAgent/useDuplicateAgent/useDeleteAgent）+ 新建 `agentCredentials.ts`/`runs.ts`/`quota.ts`/`skill.ts`/`mcp.ts`。`client.ts` 加 put 方法。`typings.d.ts` 扩展 Agent(current_user_role/skills/mcp_servers/fallback_model_name) + Run/RunListResponse/RunDetail/RunEventRecord + Bearer/AKSK/Quota/Skill/MCP 类型。`config/routes.ts` 加 8 条路由（/teams/:tid/agents/new + /agents/:name + 6 Tab）。`locales/zh-CN.ts` 加 agentDetail 文案段。依赖加 `@monaco-editor/react` + `react-markdown`（SoulEditor 双栏 Monaco+预览，React.lazy 懒加载）。**后端改动（admin JWT 域，2 处）**：① AgentResponse 加 `CurrentUserRole` 字段 + `resolveCallerRole` helper（平台admin/Team Owner 短路 admin，否则 agent_members role）+ getAgent/listAgents 设置；② `internal/agent/handler/runs.go` 新增 `GET /api/agents/:name/runs`（list 分页+status/source 过滤+created_at DESC）+ `GET /api/agents/:name/runs/:rid`（detail 含 input/output/metadata+事件流），`run.AdminRunStore` 接口（独立于 Store/CancelStore/CallbackStore）+ pg 实现 + sqlc `runs_admin.sql`（ListRunsByAgent/CountRunsByAgent/GetRunDetailByAgent/ListRunEventsByRun）+ `SetAdminRunStore` mount 闭包注入（同 SetCallbackRegistry 模式，NewHandler 签名不变）+ cmd/admin 装配。**22 个落地偏差**（tasks.md §22 标注）：① 沙盒 SSE 用 fetch+ReadableStream 非 EventSource（design 笔误——沙盒是 POST+Auth header，EventSource 只能 GET）；② useSSE 扩展具名事件（后端推 event:token 具名帧 onmessage 收不到）；③ 后端补 current_user_role（spec 假设响应已有，实际 AgentResponse 无此字段+RequireAgentRole 不写 ctx）；④ 后端补 list/detail runs 端点（tasks 14.3「复用 schema 无 handler」不准，admin Web 侧原无 list）；⑤ agents 无 fallback_model_name 列（SettingsTab 不实现 fallback 区块）；⑥ AgentResponse 不含 skills/mcp_servers（ConfigTab CapabilitiesSelector 不回显已选 skill/mcp，仅 tool_groups 回显）；⑦ tool_groups hardcode builtin web/file（无 list 端点）；⑧ 三态语义（tool_groups 继承全部开关；skills/mcp 多选）；⑨ reveal SK v0.1 简化（直接调 verification-token，OIDC prompt=login 留 v0.2）；⑩ cancel 走 /api/threads/:tid/runs/:rid/cancel；⑪ SandboxEvent data 形状对齐 worker eventConverter；⑫ Monaco 懒加载（extra_config 用 textarea）；⑬ AgentNew 路由对齐 /teams/:tid/agents/new（TeamDetail 跳转改）；⑭ 无 migration（复用 0004 AgentResponse + 0005 runs/run_events，current_user_role 是响应字段非 DB 列）；⑮ 后端 lint gosec G115 clampInt32；⑯ 前端 lint no-use-before-define helper 移组件前；⑰ EvalTab 占位壳；⑱ RunDetailDrawer 三 Tab + 复制到沙盒；⑲ ChatWindow 受控输入+停止按钮；⑳ Bearer OneTimeSecretModal 须勾已复制；㉑ curl Bearer/HMAC 切换；㉒ docs/web/agent-detail.md+sandbox.md。**无 migration**。后端单测全过 + agent handler 集成测试（testcontainers PG）通过 + 4 新 runs handler 单测（list/detail/503/404）+ golangci-lint 0（仅 pre-existing gosec G101 gen 文件）。前端 typecheck ✅ / lint ✅ / test 41/41 ✅（含 6 MessageBubble + 3 useSSE 具名事件新测试）/ build ✅。openspec validate --strict 通过 + archive 12 added 无冲突。迁移无（本 change 纯前端 + 2 处后端端点，无 DDL）。

**Phase 9（前端）进度 3/3 ✅ 完成（9.3 eval-panel，M6 达成）。** `add-web-eval-panel` 落地评估面板前端（纯前端 change，无后端改动/无 migration，后端 eval 12 端点 + DTO + SSE 进度由 Phase 8 `add-eval-system` 提供）：页面 6（`pages/agents/eval/{ScenarioList,ScenarioEditor,RunDetail,Compare,Templates}.tsx` 左右两栏场景列表 + sparkline + 配置快照分栏编辑 + Dashboard 摘要/时间线/图表 + Diff 对比 + 模板市场；`pages/share/EvalReport.tsx` 独立公开分享报告页 layout:false）+ 组件 9（`components/eval/{ScenarioCard,StepEditor,AssertionEditor,VarSetTable,RunProgressTimeline,ToolCallChart,TokenDistribution,JudgeScoreBar,DiffTable}` + constants 17 断言元数据/状态徽章/图表色/extractVarNames）+ hooks（`hooks/useEvalProgress.ts` fetch+ReadableStream 订阅 eval:{rid}:progress SSE + `parseEvalSSE.ts` 纯函数解析 SSE 帧 event:/data:/心跳/跨 chunk 拼接）+ service hooks 5（`services/api/{evalScenario,evalRun,evalTemplate,evalShare,evalCompare}.ts` TanStack Query 对齐 12 端点 + `agent.ts` 加 useAgentByName 供配置快照 + `client.ts` 加 put）+ EvalTab redirect（`pages/agents/tabs/EvalTab.tsx` replace 到 scenarios）+ 路由 7 + 分享路由 + typings eval DTO + locales eval 段 + docs/web/{eval-guide,eval-share}.md。依赖加 `@ant-design/charts@2.6.7`（peer react>=16.8.4 兼容 React 19 无 overrides）+ `file-saver` + `@types/file-saver`。**6 个落地偏差**（tasks.md 末尾标注）：① eval_runs.status 用 completed 非 success（0006 CHECK spec 笔误）；② useEvalProgress 用 fetch+ReadableStream 非 design「包装 useSSE」——后端 JWT 中间件只读 Authorization Bearer 不读 query token，EventSource 无法带 JWT，自写 parseEvalSSE + fetch+AbortController；③ @ant-design/charts 2.x 的 Tiny 是命名空间用 `Tiny.Line type="line"`（spec「Tiny Line」按 2.x API）；④ eslint no-use-before-define 显式 functions:false（@umijs/lint fabric 默认 functions:false 被覆盖为裸 [2]，eslint --print-config 验证，React 子组件 function declaration 在主组件后误报）；⑤ useTemplate 后端路由归属问题（templates.POST 挂 /api/eval/templates 无 :name 但 handler 读 :name，非本 change，前端按 spec 调）；⑥ 导出/报告下载用原生 fetch+file-saver（umi request 默认 JSON 解析 CSV/Markdown 误解析）。单测（parseEvalSSE 12 + useEvalProgress 8 fetch+stream mock + DiffTable 6 纯函数 + AssertionEditor 6 类型驱动 + StepEditor 5 + EvalReport 4 401/410/200 mock useShareReport）74/74 全过 + typecheck ✅ + lint 0 + build ✅（charts 集成验证）+ openspec validate --strict + 已 archive（12 added 无冲突）。**9.2↔9.3 合并冲突**已在 merge 到 main 时手工解（见「上次会话遗留」段）。**Phase 9 全部完成（M6：Web 全功能可用除监控外）**。
**Phase 10（运维）进度 1/2（monitoring-helm）。** `add-monitoring-and-helm` 落地监控告警 + K8s Helm Chart（Phase 10 可并行二之一，独立 worktree `phase10/monitoring-helm`）：`internal/metrics`（registry.go `DefaultRegistry` 仅供 cronjobs push 用 + `NewCounter/CounterVec`/`NewGauge/GaugeVec`/`NewHistogram/HistogramVec` helper + `MustRegisterStandard` 注册 Go runtime+process collectors；pushgateway.go `PushToGateway(ctx,baseURL,jobName,instance,reg)` 用 `prometheus/push` 子包无新依赖，空 baseURL/jobName 跳过，失败 WARN 返 error 不影响退出码）。**/metrics 端点三进程已就绪**（bootstrap-http-server admin/gateway `httpserver/server.go:214`、add-worker-with-eino worker `probe.go:53`，本 change 不重建）；**admin/gateway 原缺 Go runtime baseline 指标，经 `httpserver` setup 加 `agentmetrics.MustRegisterStandard(registry)` 补齐**（worker probe 已有）。config 加 `MetricsConfig.PushgatewayURL`（默认空开发友好，Helm ConfigMap 显式设 `http://pushgateway:9091`）+ envBoundKeys + setDefault。**Grafana Dashboard 4 个**（`deploy/grafana/dashboards/`：overview 8 panel 含 admin vs gateway 流量按 instance 切片 / agent-detail 8 / eval 7 / quota 6，PromQL 对齐真实指标名+label——worker/cancel/http 无 agent_id 高基数标签仅 eval/quota/a2a 可切片）。**AlertManager 9 告警**（`deploy/prometheus/rules/pheromoneai-alerts.yaml`：WorkerHeartbeatLag P1/RedisDisconnected P1/AdminUnhealthy P1/GatewayUnhealthy P1/CronjobFailure P2/QuotaBreachStorm P2/LLMErrorRateHigh P2/A2ATimeoutSpike P2/EvalRunFailureRate P3，PromQL 对齐真实指标名）。**Helm Chart `deploy/helm/pheromoneai/`**：Chart.yaml（bitnami pg v15.5.38/redis v20.13.4/minio v14.10.5 + prometheus-community pushgateway v2.17.0 依赖，`helm dependency build` 已拉）+ values.yaml（admin/gateway/worker/cronjobs 各自 image.tag override 支持独立发布节奏 + secrets 占位 + bundled/external 依赖开关）+ `_helpers.tpl`（labels/podLabels/image per-binary tag override/pod+container SecurityContext/commonEnv 共享 env+secrets/postgresHost/redisURL/objectStoreEndpoint bundled-vs-external 切换/serviceAccountName）+ 模板（admin/gateway 各 deployment+service+ingress+pdb、worker deployment+service 仅 probe、cronjobs.yaml 7 CronJob range 生成 task 名 `_`→`-` 转 RFC1123、configmap 渲染 config.yaml 对齐 configs/default.yaml、secret 共享 required 强制注入、servicemonitor 3 个 30s、prometheusrule `.Files.Get` 渲染、networkpolicy admin/gateway/worker /metrics 仅 prometheus 命名空间 + egress 收紧、serviceaccount 4 个）+ `.helmignore`/`.gitignore`（charts/Chart.lock 不 commit）。**docs**: deployment.md（Helm 部署+独立发布节奏+secrets+外部依赖+扩缩）+ observability.md（指标/日志/告警速查+label 约定+dashboard 挂载）+ runbook/README.md（8 故障处置）+ README 快速部署段。**5 个落地偏差**（tasks.md 顶部标注，以现有代码为准）：① /metrics 端点已存在不重建（task 2 笔误）；② `DefaultRegistry` 不替换各包已注册指标避双重注册 panic（task 1.1/1.2 笔误，各包已注册到 srv.Registry/probe.Registry）；③ cronjobs 不挂 /metrics 靠 Pushgateway（task 2 cronjobs 行），cronjobs main 由并行 `add-cronjobs-and-cleanup` 实现调用 PushToGateway，本 change 落 helper+测试不实际改 cronjobs main（软依赖 10.1 并行可内联 push.New）；④ `metrics.pushgateway_url` 默认空非 `http://pushgateway:9091`（Helm ConfigMap 注入生产值）；⑤ CI 扩展（helm lint/package/multi-arch/4 binary 同 release）属 bootstrap-ci-pipeline follow-up 不在本 change。无 migration（纯 Go metrics helper + 部署 YAML/JSON）。单测（registry 6+pushgateway 4 全过，httptest 模拟 pushgateway 覆盖 success/fail/no-op/empty-job）+ lint 0（本 change 改动包 internal/metrics/httpserver/config 0 issue；goimports 修 server.go import 序+registry.go 删多余 ConstLabels）+ `helm lint` 通过 + `helm template` 渲染验证（admin/gateway/worker Deployment+Service+Ingress+PDB、7 CronJob、ConfigMap、Secret、3 ServiceMonitor、PrometheusRule、6 NetworkPolicy、4 ServiceAccount 全正确）+ openspec validate --strict 通过 + 已 archive（4 added 无冲突：worker-eino /metrics 端点装配、redis-streambridge admin+gateway 同进程 /metrics + CronJob Pushgateway 集成、web-frontend 监控外置到 Grafana）。**注意并行冲突**：10.2 与 10.1 代码层独立（10.2 建 internal/metrics + deploy/*，10.1 建 internal/cronjobs + cmd/cronjobs/main.go），唯一软依赖 10.1 想用 PushToGateway helper（并行时内联，10.2 落地后可选重构），无文件重叠无 migration 冲突。**helm cache 踩坑**：本机 helm 有不可达内网 repo（cm-* harbor）致 `helm dependency build` cache 文件缺失报错，需给空 index 文件（`apiVersion: v1\nentries: {}\ngenerated: ...`）修复才能 build bitnami 依赖。
**Phase 10（运维）进度 2/2。** `add-cronjobs-and-cleanup` 落地 7 个定时清理任务统一执行入口（独立 `cmd/cronjobs` binary，K8s CronJob 调度 `-task=<name>` 单任务 / `-all` 开发用，PG Advisory Lock leader election 防多副本并发，Pushgateway push 指标）：`internal/cronjobs`（leader.go `Locker` 接口 + `pgLocker`（`pgxpool.Acquire` 拿专属连接绑定会话锁，pg_try_advisory_lock/unlock 同连接）+ `withAdvisoryLock`（拿锁失败→ran=false skipped / 成功→defer unlock+fn）/`WithAdvisoryLock`（公开，接 pool）+ 锁常量 1001-1007；metrics.go `NewMetrics(reg)` nil-safe，`cronjob_runs_total{task,status}`+`cronjob_duration_seconds{task}`+7 业务 Counter；runner.go `Runner`（task 注册表 + `Run`/`RunAll`，`runTask` 拿锁→fn→记 success/error/skipped+duration）+ `SetStore`；store.go `Store` 接口 consumer-side + `UserAgent`/`FactPair`/`PurgeAgentResult` 类型；7 任务文件：worker_heartbeat_timeout（单 UPDATE 重置 running→pending WHERE 心跳超 30s，不重置 interrupted）/agent_purge（批量循环 SelectPurgeableAgents LIMIT batch → 逐 agent PurgeAgent 事务级联）/team_purge（单 DELETE RETURNING，NOT EXISTS 保护未清 agents 的 Team）/memory_retention（三步：PruneFactsByCount 手写 CTE + DeleteMemoriesByIDs / PruneFactsByAge / PruneExpiredMemories）/memory_vector_dedup（SelectDistinctFactUserAgent → 每组 SelectFactPairsForDedup → Go 层两两 cosineSimilarity > threshold 删低 confidence，tie 删大 id）/eval_share_cleanup（PurgeExpiredShareLinks RETURNING share_token）/a2a_session_gc（SelectStaleA2ASessions source='a2a' + a2a_session_id 非空 + 'a2a-session-' 前缀 + 30d 未更新 → DeleteCheckpoint，runs 保留审计））、`internal/store/pg/cronjob_store.go`（`CronjobStore` 实现 cronjobs.Store，`PurgeAgent` 用 `pool.BeginTx` 包 9 步 DELETE 事务，`PruneFactsByCount` 手写 CTE SQL）+ `queries/cronjobs.sql` + sqlc 生成、`internal/config`（config.go `CronjobsConfig` struct + Config.Cronjobs 字段；loader.go setDefaults `cronjobs.*` 默认值 + envBoundKeys + `validateCronjobs` 仅 ComponentCronjobs 范围校验）。cmd/cronjobs/main.go 重写骨架：`-task`/`-all` flag + `bootstrap.OpenStores` + `prometheus.NewRegistry` + `NewMetrics` + `NewRunner` + `SetStore(pg.NewCronjobStore)` + `push.New(url,"pheromoneai-cronjobs").Gatherer(reg).Push()`（best-effort WARN 不影响 exit code）+ exit 0/1/2。**不挂 /metrics 端点**（短任务）。deploy/k8s/cronjobs/cronjobs.yaml（7 CronJob 模板，schedule 按 design 02:00-04:15 错峰 + worker_heartbeat 每分钟，concurrencyPolicy: Forbid）。docs: operations.md CronJobs 段 + runbook/cronjob-troubleshooting.md。**12 个落地偏差**（tasks.md §18 标注）：① eval_share_links 主键列名 `share_token` 非 `token`（0006）；② a2a_session_gc 的 `metadata_json->>'a2a_task'='true'` 是凭空 key（a2a 落地从不写）→ 改用 `source='a2a' + a2a_session_id IS NOT NULL`（ix_runs_a2a_session 加速）；③ agent_purge `DELETE FROM runs WHERE agent_id` → 实际列 `assistant_id`（0005 无 FK by design）；④ proposal「修改 internal/config/schema.go」笔误 → config.go + loader.go（ComponentCronjobs 已存在）；⑤ cronjobs 不挂 /metrics（短任务）仅 push（`client_golang/prometheus/push` 子包已在 go.mod 无需 go get）；⑥ Pushgateway push 失败 WARN 不影响 exit code；⑦ memory_retention 数量淘汰拆两步（sqlc 无法解析 ROW_NUMBER 别名 `rn` 在 DELETE 谓词）→ PruneFactsByCount 手写 CTE SELECT + DeleteMemoriesByIDs；⑧ agent_purge 级联封装为 PurgeAgent 事务方法（store 层 BeginTx 包 9 步）；⑨ Advisory Lock 用 pgxpool.Acquire 专属连接绑定会话锁（Locker 接口抽象 pgLocker+fakeLocker）；⑩ `Ids`→`IDs`（revive var-naming，sqlc query 名 DeleteMemoriesByIDs）；⑪ gosec G115 config int→int32 用 clampInt32 helper；⑫ 集成测试 seed SQL 拆单语句（pgx extended protocol 拒绝带参数多语句 Exec 42601）。无 migration（复用 0002/0004/0005/0006/0010/0013）。单测全过 + testcontainers PG 集成（7 任务跑真 PG + Advisory Lock 互斥两 goroutine 恰一 ran=true）+ lint 0 + openspec validate --strict 通过 + 已 archive（8 added 无冲突）。**Phase 10 全部完成（M7 达成：helm install 一键部署 + Grafana 看到指标 + 7 定时任务运行）**。无 migration（迁移序号不变，下一个带 schema 的 change 从 0014 起）。**10.1↔10.2 合并冲突**已在 merge 到 main 时手工解（config.go/loader.go 各加 CronjobsConfig+MetricsConfig 段、HANDOFF 进度表+总结段、worker-eino spec /metrics 端点装配 + 心跳巡检 cronjob 两个 Requirement 并存）。
