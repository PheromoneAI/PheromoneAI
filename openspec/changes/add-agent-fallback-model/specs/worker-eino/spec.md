## MODIFIED Requirements

### Requirement: 模型重试与 fallback

系统 SHALL 在主模型遇到 5xx / 网络超时时退避重试 3 次，仍失败时切换到 `Agent.fallback_model_name`（若配置且预加载成功）再试 1 次。fallback 触发条件 SHALL 复用重试判断：4xx（认证/参数错误）不重试也不切 fallback，非 4xx 错误在重试耗尽后切 fallback。

#### Scenario: 5xx 退避重试

- **WHEN** LLM Provider Generate 返回 5xx 或网络错误
- **THEN** Runner 内 wrapper 按 500ms / 1s / 2s 退避重试，共 3 次

#### Scenario: 4xx 不重试

- **WHEN** Provider 返回 4xx（认证失败、参数错误）
- **THEN** 立即 fail run，不重试
- **AND** 不切换到 fallback 模型（4xx 换模型同样会失败）

#### Scenario: fallback 模型

- **WHEN** 主模型 3 次重试仍失败（非 4xx）
- **AND** Agent.fallback_model_name 非空
- **AND** Worker 启动 run 时已预加载 fallback 模型成功
- **THEN** Runner 用预加载的 fallback 模型再试 1 次
- **AND** 仍失败则 UpdateRunStatus('failed', error_message="model_unavailable: primary and fallback exhausted")

#### Scenario: 无 fallback 直接 fail

- **WHEN** 主模型 fail 且 fallback_model_name 为空
- **THEN** 直接 fail run，error_message="model_unavailable: primary exhausted"

#### Scenario: fallback 预加载失败降级

- **WHEN** Agent.fallback_model_name 非空
- **AND** Worker 启动 run 时预加载 fallback 模型失败（模型已被禁用/删除）
- **THEN** Worker 记录 WARN 日志，降级为无 fallback
- **AND** 主模型失败时按「无 fallback 直接 fail」处理（error_message="model_unavailable: primary exhausted"）
- **AND** run 不因 fallback 预加载失败而提前 fail

#### Scenario: fallback 预加载

- **WHEN** Worker 启动一个 run 且 Agent.fallback_model_name 非空
- **THEN** Worker SHALL 在加载主模型后、装配 eino agent 前预加载 fallback 模型
- **AND** 预加载复用 LoadEinoModel（享有同一 LRU 缓存）
- **AND** 将 fallback 模型实例注入 eino ModelFailoverConfig.GetFailoverModel 回调
