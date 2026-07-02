## Why

`worker-eino` spec 早已规划「主模型 5xx/超时重试 3 次仍失败 → 切换到 `Agent.fallback_model_name` 再试 1 次」,但 `agents` 表从未加 `fallback_model_name` 列(spec 9.2 笔误,Phase 6 落地时记为"待该列落地"),导致 Worker 装配时 `ModelFailoverConfig` 没接、前端 typing 留了字段但无 UI 配置。生产环境主模型抖动(限流、临时 5xx)时 run 直接失败,无兜底。本次补齐数据列 + Worker failover 装配 + 前端配置 UI,把 spec 已规划的能力兑现。

## What Changes

- **数据层**:migration 0017 给 `agents` 表加 `fallback_model_name VARCHAR(128)`(nullable,语义同 `model_name`——存 `team_models.id`,无 FK,延后约定)。`AgentRow` / `AgentResponse` / `CreateAgentRequest` / `UpdateAgentRequest` 加该字段。
- **publish 校验**:`POST /api/agents/:name/publish` 校验若 `fallback_model_name` 非空,必须存在、`enabled`、且**属于当前 Agent 的 Team**(防跨 Team 引用其他 Team 的模型配置)。校验失败返回 400 `invalid_fallback_model`。
- **Worker failover 装配**:`buildEinoAgent` 接入 eino `adk.ModelFailoverConfig`——启动 run 时预加载 fallback 模型(同 Team 归属已由 publish 校验保证),构造 `ShouldFailover`(复用现有 `is4xxError`:4xx 不切,非 4xx 才切)+ `GetFailoverModel`(返回预加载的备用模型),`MaxRetries=1`。
- **失败语义对齐 spec**:主模型重试 3 次仍失败 → 切 fallback 再试 1 次 → 仍失败 `error_message="model_unavailable: primary and fallback exhausted"`;无 fallback → `"model_unavailable: primary exhausted"`(现行行为)。
- **前端**:SettingsTab 加「备用模型」下拉(从 `useTeamModels` 取 enabled 模型,留空=不启用);AgentNew 创建向导第 3 步同步加该下拉;ConfigTab 编辑回显。typing 已有 `fallback_model_name?` 字段,无需改类型。
- **文档**:`docs/agent-lifecycle.md` / `docs/operations.md` 更新 fallback 段(从"暂未接"改为已实现)。

## Capabilities

### New Capabilities

无。

### Modified Capabilities

- `agent-platform`:Agent 增加 `fallback_model_name` 字段(可选);publish 校验 fallback 模型存在 + enabled + 同 Team 归属。
- `worker-eino`:Worker 装配 eino `ModelFailoverConfig`,主模型重试耗尽后切 fallback 模型再试 1 次(spec「模型重试与 fallback」Requirement 兑现)。

## Impact

- **migration 0017**:`agents` 加列(纯 nullable 加列,无锁表风险;0016 已被 hub-review-and-user-ban 占用)。
- **后端**:`internal/agent`(store/handler/types/publish 校验)、`internal/worker`(agent_build.go 接 failover、runner.go 预加载 fallback)、`internal/store/pg/queries/agents.sql`(SELECT 加列)、sqlc 重新生成。
- **前端**:`web/src/pages/agents/tabs/SettingsTab.tsx`、`AgentNew.tsx`、`ConfigTab.tsx` 加备用模型下拉;`web/src/services/api/teamModel.ts` 已有 `useTeamModels` 复用。
- **依赖**:无新依赖——eino v0.9.1 `adk.ModelFailoverConfig` 已在 go.mod。
- **无 BREAKING**:纯加列 + 加可选字段,旧客户端不传 `fallback_model_name` 行为不变。
