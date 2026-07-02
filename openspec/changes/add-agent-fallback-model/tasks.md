## 1. 数据层 migration + sqlc

- [ ] 1.1 创建 `migrations/0017_agents_fallback_model.up.sql`：`ALTER TABLE agents ADD COLUMN IF NOT EXISTS fallback_model_name VARCHAR(128);` + COMMENT（指向 team_models.id，主模型重试耗尽后的备用模型，null=不启用）
- [ ] 1.2 创建 `migrations/0017_agents_fallback_model.down.sql`：`ALTER TABLE agents DROP COLUMN IF EXISTS fallback_model_name;`
- [ ] 1.3 `internal/store/pg/queries/agents.sql`：相关 SELECT（GetAgent/ListAgents/ListPublicAgents 等）列列表加 `a.fallback_model_name`；INSERT/UPDATE 语句加该列
- [ ] 1.4 运行 sqlc 重新生成（`$(go env GOPATH)/bin/sqlc generate`，v1.31.1），确认 gen 代码含 FallbackModelName 字段

## 2. Agent 领域层 + store

- [ ] 2.1 `internal/agent/store.go`：`AgentRow` 加 `FallbackModelName string`（"" when NULL）
- [ ] 2.2 `internal/agent/types.go`：`AgentResponse` 加 `FallbackModelName string json:"fallback_model_name,omitempty"`；`CreateAgentRequest` / `UpdateAgentRequest` 加 `FallbackModelName *string`（tri-state 指针，nil=不改）
- [ ] 2.3 `internal/agent/store.go`：pg store 的 row→AgentRow 映射加 FallbackModelName；CreateAgentParams / UpdateAgentParams 加该字段

## 3. publish 校验（同 Team + enabled + 存在）

- [ ] 3.1 `internal/agent/handler/lifecycle.go`（publishAgent）：publish 时若 `ag.FallbackModelName != ""`，调 store 查 fallback 模型行，校验存在 + enabled + team_id == ag.TeamID
- [ ] 3.2 失败返回 400 `invalid_fallback_model`（用 httperr，details.reason 区分 not_found/disabled/cross_team），不修改 status
- [ ] 3.3 `internal/agent/store.go`：补「按 id + team_id 查 model 行」查询 `GetTeamModelInTeam(ctx, modelID, teamID)`——`SELECT * FROM team_models WHERE id = $1 AND team_id = $2`（命名对齐现有 `GetTeamModelByProviderAndName`；fallback_model_name 存 team_models.id，语义同 model_name）。注意现有 `GetAgentModelRef` 是 agent→model JOIN 不可直接复用，需新查询或复用 GetModelByID 后 handler 层校验 team_id

## 4. Worker failover 装配

- [ ] 4.1 `internal/worker/runner.go` Execute：加载主模型后，若 `ag.FallbackModelName != ""`，调 `r.models.LoadEinoModel(runCtx, ag.FallbackModelName)` 预加载备用模型；失败记 WARN 并降级为 nil（不 fail run）
- [ ] 4.2 `internal/worker/runner.go` `buildAgent` 签名加 `fallbackCM model.EinoChatModel` 参数，传递给 `buildEinoAgent`。**调用点同步更新**：主路径 `runner.go` Execute 传预加载的 fallbackCM；eval 路径 `eval_executor.go:60` 传 `nil`（eval 按 Non-Goal 不启用 failover）
- [ ] 4.3 `internal/worker/agent_build.go` `buildEinoAgent` 签名加 `fallbackCM model.EinoChatModel`：当非 nil 时构造 `adk.ModelFailoverConfig`（MaxRetries=1，ShouldFailover=`err!=nil && !is4xxError(err)`，GetFailoverModel 返回 fallbackCM），赋给 `agentCfg.ModelFailoverConfig`
- [ ] 4.4 `runner.go` `failRun` 错误消息对齐 spec：主模型 fail + 有 fallback 预加载成功 → "primary and fallback exhausted"；无 fallback 或预加载失败 → "primary exhausted"（确认 eino failover 耗尽后返回的 error 能落到 failRun 的 model_unavailable 分支）
- [ ] 4.5 `SetAgentBuilder` 测试注入签名同步加 `fallbackCM` 参数；更新所有 external test 的 scripted agent 注入点

## 5. 前端配置 UI

- [ ] 5.1 `web/src/pages/agents/AgentNew.tsx`：创建向导第 3 步「模型与能力」加「备用模型」下拉（从 `useTeamModels(tid)` 取 enabled 模型，allowClear，留空=不启用）；`buildPayload` 把 `fallback_model_name` 写入 CreateAgentRequest
- [ ] 5.2 `web/src/pages/agents/tabs/SettingsTab.tsx`：加「备用模型」下拉（同数据源），PATCH 提交 fallback_model_name
- [ ] 5.3 `web/src/pages/agents/tabs/ConfigTab.tsx`：编辑表单回显 `agent.fallback_model_name`（AgentResponse 已含该字段），CapabilitiesSelector 上方或模型选择旁加下拉
- [ ] 5.4 `web/src/locales/zh-CN.ts`：加 `fallbackModel` / `fallbackModelPlaceholder` 等文案

## 6. 测试

- [ ] 6.1 后端单测：publish 校验 4 场景（fallback 不存在/已禁用/跨 Team/null 通过）—— `internal/agent/handler` lifecycle_test
- [ ] 6.2 后端单测：AgentResponse 序列化含 fallback_model_name、Create/Update 透传该字段
- [ ] 6.3 Worker 单测：buildEinoAgent 配置了 fallback 时 agentCfg.ModelFailoverConfig 非 nil + ShouldFailover/GetFailoverModel 行为；fallback 为 nil 时不设 ModelFailoverConfig
- [ ] 6.4 Worker 单测：fallback 预加载失败降级（mock LoadEinoModel 第二次返 error）→ fallbackCM 为 nil + WARN 日志 + run 不提前 fail
- [ ] 6.5 集成测试（testcontainers PG）：migration 0017 up/down 往返；publish 端到端校验同 Team
- [ ] 6.6 前端：typecheck + lint + build 通过

## 7. 文档 + lint + archive

- [ ] 7.1 `docs/agent-lifecycle.md`：数据模型加 fallback_model_name 字段说明
- [ ] 7.2 `docs/operations.md`：fallback 段从「暂未接」改为已实现（接 eino ModelFailoverConfig，MaxRetries=1，4xx 不切）
- [ ] 7.3 后端 golangci-lint 改动包 0 issue（gocyclo<15 / errorlint / gosec G115 钳制 / nilerr 标注）
- [ ] 7.4 `openspec validate add-agent-fallback-model --strict` 通过
- [ ] 7.5 archive：`openspec archive add-agent-fallback-model`（本 change 占用 0017，archive 后下一个迁移从 0018 起约定，无标题冲突）
