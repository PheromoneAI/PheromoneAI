## Context

`worker-eino` spec 的「模型重试与 fallback」Requirement 规定:主模型 5xx/超时退避重试 3 次仍失败时,切换到 `Agent.fallback_model_name` 再试 1 次。Phase 6 落地 `add-worker-with-eino` 时发现 `agents` 表无 `fallback_model_name` 列(spec 9.2 笔误),记为"待该列落地",于是 `buildEinoAgent` 只接了 eino `ModelRetryConfig`(重试),没接 `ModelFailoverConfig`(切备用模型)。前端 `Agent` typing 留了 `fallback_model_name?` 字段但无 UI 配置。

eino v0.9.1 `adk.ModelFailoverConfig` 已在 go.mod,机制现成:配置后每次 ChatModel 调用先试主模型,失败按 `ShouldFailover` 判断是否切,切则调 `GetFailoverModel` 取备用模型。与 `ModelRetryConfig` 协同——重试耗尽后 `outputErr` 是 `*RetryExhaustedError`,failover 在重试之后触发,顺序正是 spec 要求。

现状关键代码:
- `internal/worker/runner.go:252` `LoadEinoModel(runCtx, ag.ModelName)` 加载主模型。
- `internal/worker/agent_build.go:21` `buildEinoAgent(ctx, ag, cm, tools, cfg)` 装配,设了 `ModelRetryConfig`,没设 `ModelFailoverConfig`。
- `internal/model/loader.go:102` `LoadEinoModel` 返回 `EinoChatModel`(eino `model.BaseModel[*schema.AgenticMessage]` 别名),内部 LRU 缓存 + `loadRowAndKey` 拒绝 disabled/missing。
- `agent-platform spec.md:78` 已把 `fallback_model_name` 列入「publish 允许字段」(标 v0.1 可选),但数据模型表(line 20 附近)尚无此列,publish 校验 Requirement 也未覆盖 fallback。

## Goals / Non-Goals

**Goals:**
- `agents` 表加 `fallback_model_name` 列(nullable,语义同 `model_name`)。
- publish 时校验 fallback 模型存在 + enabled + **同 Team 归属**。
- Worker 装配 `ModelFailoverConfig`,启动 run 时预加载 fallback,主模型重试耗尽后切 fallback 再试 1 次。
- 前端 SettingsTab + AgentNew + ConfigTab 提供备用模型下拉。
- 失败 error_message 对齐 spec("primary and fallback exhausted" / "primary exhausted")。

**Non-Goals:**
- 不做 fallback 链(多个备用模型依次切)——spec 只要求 1 个,`MaxRetries=1`。
- 不给 `fallback_model_name` 加 FK——与 `model_name` 一致延后约定(现有 model_name 也无 FK)。
- 不在 run_events 记录 failover 事件(用户决策:本次不含"状态可见")。
- 不动 A2A / eval / sandbox 路径的模型加载(它们复用同一 `buildEinoAgent`,自动受益,无需额外改)。
- 不实现 fallback 模型自身的重试(复用主模型同一 `ModelRetryConfig`,fallback 也享 3 次重试——这是 eino 默认行为,符合直觉)。

## Decisions

### D1: fallback 模型在 publish 时校验 + Worker 启动时预加载(非 failover 时按需)

**选择**:publish 校验 fallback 存在+enabled+同 Team;Worker 启动 run 时预加载 fallback 模型(与主模型一起 `LoadEinoModel`),`GetFailoverModel` 直接返回预加载实例。

**理由**:failover 发生时主模型已在抖动,此时再去 DB 查 + 解密 API Key + 构造 model,任何一步失败都会让本可救回的 run 失败。预加载把不确定性前移到 run 启动(启动失败本就会 fail run,语义清晰)。publish 校验则让配错(指向已禁用/不存在/跨 Team 模型)在发布时即被发现,而非等到 run 失败。

**备选**:仅 failover 时按需加载。被否——failover 路径越短越稳,且按需加载失败需额外区分"主模型 fail + fallback 加载 fail"与"主模型 fail + fallback 调用 fail",error_message 语义复杂。

**预加载失败处理**:Worker 启动时若 fallback 预加载失败(模型刚被禁用/删除),**不 fail run**,降级为"无 fallback"(WARN 日志),run 继续用主模型。理由:publish 后到 run 之间模型可能被改,fallback 是兜底而非必需,不应因兜底不可用而阻止主模型正常运行。

### D2: fallback 必须同 Team 归属

**选择**:publish 校验 `fallback_model_name` 指向的 `team_models` 行 `team_id` 必须等于 Agent 的 `team_id`。

**理由**:`LoadEinoModel` 当前 unscoped by team(注释:worker 已解析 agent→model),不校验归属。若允许跨 Team 引用 fallback,等于让 Agent A 的 run 去用 Team B 的模型配置(消耗 B 的配额/Key),违背 Team 隔离。主模型 `model_name` 也应同 Team(现有 spec 未显式校验,但语义隐含);本次 fallback 显式校验同 Team,主模型沿用现状不动(避免扩大范围)。

### D3: ShouldFailover 复用 is4xxError 判断

**选择**:`ShouldFailover(ctx, msg, err) = err != nil && !is4xxError(err)`。即 4xx(认证/参数错误)不切,非 4xx(5xx/网络/超时/未知)才切。

**理由**:4xx 是配置错误(坏 API Key、非法参数),换备用模型一样会 4xx,切了浪费一次调用。非 4xx 才是模型侧临时故障,切备用有意义。与现有 `ModelRetryConfig.ShouldRetry` 逻辑一致(`!is4xxError`)。`is4xxError` 是保守字符串匹配,复用避免重复实现。

**注意**:eino 文档说明,当 `ModelRetryConfig` 也配置时,`outputErr` 是 `*RetryExhaustedError` 而非原始 error。`is4xxError` 对 `RetryExhaustedError.LastErr` 的字符串仍能命中 4xx 标记(因为 LastErr.Error() 包含原始错误信息),4xx 重试耗尽后不会误切——符合预期。

### D4: MaxRetries=1,GetFailoverModel 返回预加载的备用模型

**选择**:`ModelFailoverConfig.MaxRetries = 1`,`GetFailoverModel` 忽略 `failoverCtx.Attempt`(只支持 1 个备用),直接返回预加载的 fallback `EinoChatModel` + nil input(用原始输入)。

**理由**:spec 要求"再试 1 次",`MaxRetries=1` 语义正是"`GetFailoverModel` 最多调一次"。eino 的 `lastSuccessModel` 机制会优先试上次成功的模型,首次 failover 时无 lastSuccess,直接走 `GetFailoverModel`。

### D6: 泛型实例化类型对齐

**选择**:`ChatModelAgentConfig = TypedChatModelAgentConfig[*schema.Message]`,故 `agentCfg.ModelFailoverConfig` 字段类型为 `*ModelFailoverConfig[*schema.Message]`。`ShouldFailover` 的 `outputMessage` 参数类型是 `*schema.Message`(可 nil),`GetFailoverModel` 返回 `model.BaseModel[*schema.Message]`。预加载的 `fallbackCM` 类型 `model.EinoChatModel = einomodel.BaseChatModel` 即 `BaseChatModel[*schema.Message]`,与 `GetFailoverModel` 返回类型直接对齐,无需适配。

**理由**:`buildEinoAgent` 用 `adk.NewChatModelAgent`(非 AgenticMessage 变体),整条链路统一在 `*schema.Message` 上,泛型不匹配是编译期错误,实现时须确认回调签名与 `M = *schema.Message` 一致。

### D5: fallback 预加载接口扩展

**选择**:`ModelLoader` 接口不动(仍只暴露 `LoadEinoModel`),Worker 在 `runner.go` 加载主模型后,若 `ag.FallbackModelName != ""`,额外调一次 `r.models.LoadEinoModel(runCtx, ag.FallbackModelName)` 拿备用模型,把 `(cm, fallbackCM)` 一起传给 `buildAgent` → `buildEinoAgent`。

**理由**:`LoadEinoModel` 已有 LRU 缓存,二次调用同主模型流程,无需新接口。`buildEinoAgent` 签名加一个 `fallbackCM model.EinoChatModel`(nil 表示无 fallback),内部仅在非 nil 时构造 `ModelFailoverConfig`。

**AgentBuilder 注入点**:`SetAgentBuilder` 测试签名需同步加 `fallbackCM` 参数(现有 external test 注入 scripted agent,签名变更需更新)。

## Risks / Trade-offs

- **[Risk] 预加载 fallback 增加 run 启动开销** → 一次额外 `LoadEinoModel`(命中 LRU 缓存时几乎零成本;未命中则多一次 DB 读 + 解密)。可接受:fallback 是可选配置,不配则零开销。
- **[Risk] fallback 模型与主模型 provider 不同,token 计费/限流维度变化** → 不影响正确性,run_events 的 token 统计按实际调用模型记录。metric label `model_provider` 会反映 fallback provider,符合可观测预期。
- **[Risk] `is4xxError` 字符串匹配误判** → 现有行为,本次不放大。false negative(4xx 当成可切)最坏多调一次备用模型(也 4xx),不损正确性。
- **[Trade-off] 不记录 failover 事件到 run_events** → 用户在 run 详情看不到"本次触发了 fallback"。本次 Non-Goal,后续可加 `model_failover` 事件。
- **[Trade-off] publish 校验同 Team 但主模型未校验** → 主模型跨 Team 引用是 pre-existing 行为,本次不扩大范围。fallback 显式同 Team 是向前修正。

## Migration Plan

1. migration 0017 `ALTER TABLE agents ADD COLUMN fallback_model_name VARCHAR(128)`(nullable,无默认,纯加列无锁表;0016 已被 hub-review-and-user-ban 占用)。
2. sqlc 重新生成(`agents.sql` SELECT 列表加 `fallback_model_name`)。
3. 后端 store/handler/types/worker 装配 + publish 校验。
4. 前端下拉。
5. **回滚**:migration 0017 down `DROP COLUMN fallback_model_name`。`fallback_model_name` 全程 nullable,回滚后旧 Agent 行该列为 NULL,Worker 视为无 fallback,行为等价于现状。

## Open Questions

无。四个关键决策(校验时机/同 Team/前端范围/failover 触发条件)已与用户确认。
