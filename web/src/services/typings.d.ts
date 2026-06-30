/**
 * 与后端对齐的 API 类型定义。
 *
 * 后端契约来源：
 * - internal/team/types.go（Team / Member / Onboarding DTO）
 * - internal/model/dto.go（TeamModel DTO）
 * - internal/agent/types.go（Agent DTO）
 * - internal/pkg/httperr（统一错误响应体）
 *
 * 字段以后端 Go struct 的 json tag 为准。
 */
declare namespace API {
  /** GET /api/auth/me 返回的当前登录用户 */
  type CurrentUser = {
    user_id: string;
    username: string;
    display_name: string;
    avatar_url?: string;
    email?: string;
    is_platform_admin: boolean;
    /** 当前选中的 Team 上下文（首登 onboarding 后写入） */
    current_team_id?: string;
    current_team_role?: TeamRole;
  };

  type TeamRole = 'owner' | 'admin' | 'member';

  type AgentRole = 'admin' | 'write' | 'read';

  /**
   * Agent 已绑定 Skill 引用（后端 agent.SkillRef，无 json tag → 大写键名）。
   * GET /api/agents/:name 详情回显；保存绑定用 skill_id 数组。
   */
  type AgentSkillRef = {
    Name: string;
    Version: string;
  };

  /** Agent 已绑定 MCP server 引用（后端 agent.MCPRef，无 json tag → 大写键名） */
  type AgentMCPRef = {
    Name: string;
  };

  /** 模型 provider 枚举（internal/model/providers 注册的三个 builtin） */
  type ModelProvider = 'anthropic' | 'openai' | 'qwen';

  // --- Team ---------------------------------------------------------------

  /** POST /api/teams 请求体（CreateTeamRequest） */
  type CreateTeamRequest = {
    name: string;
    description?: string;
    avatar?: string;
  };

  /** PATCH /api/teams/:tid 请求体（UpdateTeamRequest，全指针 tri-state） */
  type UpdateTeamRequest = {
    name?: string;
    description?: string;
    avatar?: string;
  };

  /** Team 实体（TeamResponse，后端 toTeamResponse 产出） */
  type Team = {
    team_id: string;
    name: string;
    description: string;
    avatar: string;
    member_count: number;
    agent_count: number;
    /** 调用者在该 Team 的角色；admin 跨 Team 视图为 'admin' */
    role: TeamRole;
    created_at: string;
    updated_at: string;
  };

  /** GET /api/teams 响应（TeamListResponse） */
  type TeamListResponse = {
    items: Team[];
    total: number;
    page: number;
    page_size: number;
  };

  // --- Team Member --------------------------------------------------------

  /** POST /api/teams/:tid/members 请求体（AddMemberRequest） */
  type AddMemberRequest = {
    user_id: string;
    role: TeamRole;
  };

  /** PATCH /api/teams/:tid/members/:uid 请求体（UpdateMemberRoleRequest） */
  type UpdateMemberRoleRequest = {
    role: TeamRole;
  };

  /** Member 实体（MemberResponse） */
  type Member = {
    user_id: string;
    display_name: string;
    avatar: string;
    role: TeamRole;
    joined_at: string;
  };

  /** GET /api/teams/:tid/members 响应（gin.H{items,total}） */
  type MemberListResponse = {
    items: Member[];
    total: number;
  };

  // --- Team Model ---------------------------------------------------------

  /** POST /api/teams/:tid/models 请求体（CreateModelRequest） */
  type CreateModelRequest = {
    name: string;
    provider: ModelProvider;
    model_name: string;
    api_base_url?: string;
    api_key: string;
    default_max_tokens?: number;
    default_temperature?: number;
    default_top_p?: number;
    rate_limit_per_min?: number;
    max_tokens_per_day?: number;
    enabled?: boolean;
  };

  /** PATCH /api/teams/:tid/models/:id 请求体（UpdateModelRequest，全指针 tri-state） */
  type UpdateModelRequest = {
    name?: string;
    api_base_url?: string;
    /** 留空不修改；非空覆盖（后端 audit 记 rotate_key） */
    api_key?: string;
    default_max_tokens?: number;
    default_temperature?: number;
    default_top_p?: number;
    rate_limit_per_min?: number;
    max_tokens_per_day?: number;
    enabled?: boolean;
  };

  /** TeamModel 实体（ModelResponse） */
  type TeamModel = {
    id: string;
    team_id: string;
    name: string;
    provider: ModelProvider;
    model_name: string;
    api_base_url: string;
    api_key_preview: string;
    default_max_tokens: number;
    default_temperature: number;
    default_top_p: number;
    rate_limit_per_min: number;
    max_tokens_per_day: number;
    enabled: boolean;
    created_at: string;
    updated_at: string;
  };

  /** GET /api/teams/:tid/models 响应（gin.H{items,total}） */
  type TeamModelListResponse = {
    items: TeamModel[];
    total: number;
  };

  // --- Onboarding ---------------------------------------------------------

  /** GET /api/onboarding 响应（OnboardingResponse） */
  type OnboardingResponse = {
    has_team: boolean;
    team_count: number;
    /** 'create_team' | 'ready' */
    suggestion: string;
  };

  // --- Admin ---------------------------------------------------------------

  /** POST /api/admin/teams/:tid/owner 请求体（AppointOwnerRequest） */
  type AppointOwnerRequest = {
    user_id: string;
  };

  // --- Agent（TeamDetail 的 Agent Tab 用，完整定义见 add-web-agent-detail-tabs）---

  /** Agent 实体（AgentResponse，后端 toAgentResponse 产出） */
  type Agent = {
    agent_id: string;
    name: string;
    description: string;
    soul: string;
    avatar: string;
    model_name: string;
    model_name_display: string;
    /** 备用模型名（agents.fallback_model_name，v0.1 可能为空） */
    fallback_model_name?: string;
    tool_groups: string[];
    tool_groups_all: boolean;
    /**
     * 已绑定 Skill 引用（agent_skills，GET /api/agents/:name 详情回显）。
     * 注意：后端 SkillRef 无 json tag，序列化键名是大写 Name/Version。
     */
    skills?: AgentSkillRef[];
    /** 已绑定 MCP server 引用（agent_mcp_servers，键名大写 Name） */
    mcp_servers?: AgentMCPRef[];
    thinking_enabled: boolean;
    reasoning_effort: string;
    status: 'draft' | 'published' | 'disabled' | 'archived';
    team_id: string;
    team_name: string;
    visibility: 'private' | 'public';
    subagent_enabled: boolean;
    max_concurrent_subagents: number;
    extra_config: Record<string, unknown>;
    created_by: string;
    created_at: string;
    updated_at: string;
    /** 调用者在该 Agent 的角色（add-web-agent-detail-tabs 后端补字段）；Team Owner 短路为 'admin' */
    current_user_role?: AgentRole;
    /** 首次发布一次性字段 */
    secret_key?: string;
    default_bearer_token?: string;
    display_once?: boolean;
  };

  /** POST /api/teams/:tid/agents 请求体（CreateAgentRequest） */
  type CreateAgentRequest = {
    name: string;
    description?: string;
    soul?: string;
    avatar?: string;
    visibility?: 'private' | 'public';
    model_name?: string;
    tool_groups?: string[];
    thinking_enabled?: boolean;
    reasoning_effort?: string;
    subagent_enabled?: boolean;
    max_concurrent_subagents?: number;
    extra_config?: Record<string, unknown>;
  };

  /** PATCH /api/agents/:name 请求体（UpdateAgentRequest，全指针 tri-state） */
  type UpdateAgentRequest = {
    name?: string;
    description?: string;
    soul?: string;
    avatar?: string;
    visibility?: 'private' | 'public';
    model_name?: string;
    tool_groups?: string[];
    thinking_enabled?: boolean;
    reasoning_effort?: string;
    subagent_enabled?: boolean;
    max_concurrent_subagents?: number;
    extra_config?: Record<string, unknown>;
  };

  /** POST /api/agents/:name/duplicate 请求体（DuplicateRequest） */
  type DuplicateAgentRequest = {
    new_name: string;
    target_team_id?: string;
  };

  /** GET /api/teams/:tid/agents 响应（AgentListResponse） */
  type AgentListResponse = {
    items: Agent[];
    total: number;
    page: number;
    page_size: number;
  };

  // --- Run（LogsTab 列表 / 详情）-------------------------------------------

  /** run 来源（runs.source CHECK 枚举） */
  type RunSource =
    | 'web'
    | 'api'
    | 'feishu'
    | 'dingtalk'
    | 'wecom'
    | 'a2a'
    | 'eval'
    | 'sandbox'
    | 'kafka';

  /** run 状态（runs.status CHECK 枚举） */
  type RunStatus =
    | 'pending'
    | 'running'
    | 'success'
    | 'failed'
    | 'cancelled'
    | 'timeout'
    | 'interrupted';

  /** GET /api/agents/:name/runs 列表项（后端 list runs 端点 DTO） */
  type RunListItem = {
    run_id: string;
    agent_id: string;
    thread_id: string;
    status: RunStatus;
    source: RunSource;
    /** 发起方（caller_agent_id，A2A 场景；其他为空） */
    caller_agent_id?: string;
    operator_user_id?: string;
    duration_ms: number;
    input_tokens: number;
    output_tokens: number;
    total_tokens: number;
    error_message?: string;
    created_at: string;
    completed_at?: string;
  };

  /** GET /api/agents/:name/runs 响应 */
  type RunListResponse = {
    items: RunListItem[];
    total: number;
    page: number;
    page_size: number;
  };

  /** GET /api/agents/:name/runs/:rid 详情（含 input/output/metadata + 事件流） */
  type RunDetail = {
    run_id: string;
    agent_id: string;
    thread_id: string;
    status: RunStatus;
    source: RunSource;
    input: unknown;
    output: unknown;
    metadata: Record<string, unknown>;
    duration_ms: number;
    input_tokens: number;
    output_tokens: number;
    total_tokens: number;
    error_message?: string;
    created_at: string;
    completed_at?: string;
    /** run_events（按 seq 排序） */
    events?: RunEventRecord[];
  };

  /** run_events 单条（LogsTab 详情抽屉事件流） */
  type RunEventRecord = {
    event_id: string;
    run_id: string;
    seq: number;
    event_type:
      | 'token'
      | 'thinking'
      | 'tool_call'
      | 'tool_result'
      | 'interrupt'
      | 'error'
      | 'end'
      | 'quota_warn';
    data: unknown;
    created_at: string;
  };

  // --- Agent Credentials（ApiTab / CredentialPanel）-----------------------

  /** POST /api/agents/:name/tokens 请求体 */
  type CreateTokenRequest = {
    name: string;
    scopes?: string[];
    expires_at?: string;
  };

  /** 创建 Bearer Token 一次性响应（tokenResponse） */
  type CreateTokenResponse = {
    id: string;
    token: string;
    name: string;
    token_prefix: string;
    scopes: string[];
    expires_at: string;
    display_once: boolean;
    warning: string;
  };

  /** Bearer Token 列表项（tokenListItem，脱敏） */
  type BearerToken = {
    id: string;
    name: string;
    token_prefix: string;
    scopes: string[];
    created_at: string;
    last_used_at: string;
    expires_at: string;
    revoked_at: string;
  };

  /** GET /api/agents/:name/tokens 响应（tokenListResponse，含 AK 摘要） */
  type TokenListResponse = {
    tokens: BearerToken[];
    access_key: AccessKeySummary | null;
  };

  /** AK 摘要（accessKeySummary，无 SK） */
  type AccessKeySummary = {
    access_key: string;
    has_secret: boolean;
    created_at: string;
  };

  /** POST /api/auth/verification-token 响应 */
  type VerificationTokenResponse = {
    verification_token: string;
  };

  /** POST /api/agents/:name/access-key/reveal | /reset 响应（一次性 SK） */
  type RevealSecretKeyResponse = {
    access_key: string;
    secret_key: string;
    display_once: boolean;
    warning: string;
  };

  // --- Quota（SettingsTab）-------------------------------------------------

  /** GET /api/agents/:name/quota 响应 / PUT 请求体（QuotaConfig） */
  type QuotaConfig = {
    enabled: boolean;
    soft_limit: boolean;
    total_tokens_limit: number;
    /** 'day' | 'week' | 'month' */
    total_tokens_window: string;
    per_user_daily_limit: number;
    per_user_hourly_limit: number;
    rpm_limit: number;
  };

  /** GET /api/agents/:name/quota/usage 响应（top callers 聚合） */
  type QuotaUsage = {
    window: string;
    top_callers: Array<{ caller: string; tokens: number; count: number }>;
  };

  /** GET /api/agents/:name/quota/history 响应（按日聚合，排除 sandbox/eval） */
  type QuotaHistory = {
    items: Array<{
      day: string;
      total_tokens: number;
      run_count: number;
    }>;
  };

  /** GET /api/teams/:tid/usage 响应（usageResponse，add-team-usage-aggregation） */
  type TeamUsageResponse = {
    total_calls: number;
    total_tokens: number;
    window_days: number;
    agents: Array<{
      agent_id: string;
      name: string;
      calls: number;
      total_tokens: number;
      rpm_current: number;
      quota_limit: number;
    }>;
    trend: Array<{
      date: string;
      calls: number;
      total_tokens: number;
    }>;
  };

  // --- Skill / MCP（Hub 页 + CapabilitiesSelector 数据源）------------------

  /** 审核状态（skills_registry.status / mcp_servers.status CHECK 枚举） */
  type ReviewStatus = 'pending' | 'published' | 'rejected';

  /** GET /api/skills 列表项（plugin.SkillResponse） */
  type Skill = {
    skill_id: string;
    name: string;
    description: string;
    version: string;
    source: string;
    allowed_tools: string[];
    enabled: boolean;
    status: ReviewStatus;
    reviewed_at?: string;
    reject_reason?: string;
    created_by?: string;
    created_at: string;
    updated_at: string;
  };

  /** GET /api/skills/:sid 详情（SkillDetailResponse = SkillResponse + content） */
  type SkillDetail = Skill & {
    content: string;
  };

  /** GET /api/mcp-servers 列表项（plugin.MCPServerResponse） */
  type MCPServer = {
    mcp_server_id: string;
    name: string;
    description: string;
    transport_type: string;
    command?: string;
    args: unknown[];
    env: Record<string, unknown>;
    server_url?: string;
    /** 敏感值被脱敏（admin full 端点返 headers_full 明文） */
    headers: Record<string, unknown>;
    callback_enabled: boolean;
    callback_param_name?: string;
    tool_search_enabled: boolean;
    enabled: boolean;
    status: ReviewStatus;
    reviewed_at?: string;
    reject_reason?: string;
    created_by?: string;
    created_at: string;
    updated_at: string;
  };

  /** GET /api/admin/mcp-servers/:id/full（MCPServerFullResponse = Response + headers_full） */
  type MCPServerFull = MCPServer & {
    headers_full?: Record<string, unknown>;
  };

  /** GET /api/skills | /api/mcp-servers 响应（gin.H{items,total}） */
  type CapabilityListResponse<T> = {
    items: T[];
    total: number;
  };

  /** POST /api/skills 响应（CreateSkillResponse） */
  type CreateSkillResponse = {
    skill_id: string;
  };

  /** POST /api/mcp-servers 响应（CreateMCPServerResponse） */
  type CreateMCPServerResponse = {
    mcp_server_id: string;
  };

  /** POST /api/mcp-servers 请求体（CreateMCPServerRequest） */
  type CreateMCPServerRequest = {
    name: string;
    description?: string;
    transport_type: string;
    command?: string;
    args?: unknown[];
    env?: Record<string, unknown>;
    server_url?: string;
    headers?: Record<string, unknown>;
    callback_enabled?: boolean;
    callback_param_name?: string;
    tool_search_enabled?: boolean;
    enabled?: boolean;
  };

  /** PUT /api/teams/:tid/agents/:name/mcp-servers 单项（PutAgentMCPServerItem） */
  type PutAgentMCPServerItem = {
    mcp_server_id: string;
    override_config?: Record<string, unknown>;
  };

  /** PUT /api/teams/:tid/agents/:name/skills 请求体（顶层 skill_id 数组） */
  type PutAgentSkillsRequest = string[];

  /** PUT /api/teams/:tid/agents/:name/mcp-servers 请求体（顶层 item 数组） */
  type PutAgentMCPServersRequest = PutAgentMCPServerItem[];

  // --- Admin 用户/审核（/api/admin/*）-------------------------------------

  /** GET /api/admin/users 列表项（userResponse） */
  type AdminUser = {
    user_id: string;
    display_name: string;
    avatar_url: string;
    is_platform_admin: boolean;
    username: string;
    is_banned: boolean;
    banned_reason?: string;
    /** deleted_at != nil 时为 true */
    deleted: boolean;
  };

  /** GET /api/admin/users 响应（gin.H{items,total}） */
  type AdminUserListResponse = {
    items: AdminUser[];
    total: number;
  };

  /** POST /api/admin/skills/:sid/review | /api/admin/mcp-servers/:id/review 请求体 */
  type ReviewRequest = {
    action: 'approve' | 'reject';
    reason?: string;
  };

  /** PATCH /api/admin/skills/:sid/visibility | /api/admin/mcp-servers/:id/visibility 请求体 */
  type VisibilityRequest = {
    enabled: boolean;
  };

  // --- Eval（评估面板，add-web-eval-panel）---------------------------------
  // 后端契约：internal/eval/store.go（DTO）+ internal/eval/handler（端点）。
  // 注意：eval_runs.status 用 completed 非 success（0006 CHECK，spec 笔误）。

  /** 断言类型（12 确定性 + 5 LLM-judge，共 17 种） */
  type AssertionType =
    | 'tool_called'
    | 'tool_not_called'
    | 'tool_sequence'
    | 'tool_call_count'
    | 'tool_arg_match'
    | 'text_contains'
    | 'text_not_contains'
    | 'text_regex'
    | 'is_json'
    | 'latency_max'
    | 'token_max'
    | 'cost_max'
    | 'llm_judge'
    | 'similarity'
    | 'factuality'
    | 'soul_compliance'
    | 'refusal_check';

  /** 断言定义（eval.Assertion） */
  type Assertion = {
    type: AssertionType;
    config?: Record<string, unknown>;
  };

  /** 断言结果（eval.AssertionResult） */
  type AssertionResult = {
    type: string;
    status: 'pass' | 'fail' | 'error';
    expected?: string;
    actual?: string;
    message?: string;
    score?: number;
  };

  /** 工具调用事件（eval.ToolCallEvent） */
  type ToolCallEvent = {
    name: string;
    args?: Record<string, unknown>;
    index: number;
  };

  /** 场景步骤定义（eval.StepDef） */
  type StepDef = {
    order: number;
    description: string;
    user_message: string;
    assertions: Assertion[];
  };

  /** eval 状态（eval_runs.status，completed 非 success） */
  type EvalRunStatus = 'pending' | 'running' | 'completed' | 'failed' | 'cancelled';

  /** 单步结果状态（eval_step_results.status） */
  type EvalStepStatus = 'pending' | 'running' | 'passed' | 'failed' | 'error';

  /** 场景 DTO（eval.ScenarioDTO） */
  type EvalScenario = {
    scenario_id: string;
    agent_id: string;
    name: string;
    description: string;
    template_id?: string;
    eval_config: Record<string, unknown>;
    var_sets: Record<string, unknown>[];
    steps: StepDef[];
    created_by: string;
    created_at: string;
    updated_at: string;
  };

  /** 模板 DTO（eval.TemplateDTO） */
  type EvalTemplate = {
    template_id: string;
    name: string;
    description: string;
    category: string;
    source: string;
    created_by?: string;
    scenario_json: Record<string, unknown>;
    usage_count: number;
  };

  /** eval 运行 DTO（eval.EvalRunDTO） */
  type EvalRun = {
    eval_run_id: string;
    scenario_id: string;
    agent_id: string;
    snapshot_config: Record<string, unknown>;
    status: EvalRunStatus;
    total_test_cases: number;
    passed_test_cases: number;
    failed_test_cases: number;
    error_test_cases: number;
    total_steps: number;
    passed_steps: number;
    failed_steps: number;
    total_tokens: number;
    total_duration_ms: number;
    avg_latency_ms: number;
    started_at?: string;
    completed_at?: string;
    created_by: string;
    created_at: string;
    error_message?: string;
  };

  /** 单 test_case 结果（eval.RunResultDTO） */
  type EvalRunResult = {
    result_id: string;
    eval_run_id: string;
    test_index: number;
    input_vars: Record<string, unknown>;
    status: EvalStepStatus;
    total_steps: number;
    passed_steps: number;
    failed_steps: number;
    total_tokens: number;
    duration_ms: number;
    thread_id?: string;
  };

  /** 单步结果（eval.StepResultDTO） */
  type EvalStepResult = {
    step_result_id: string;
    result_id: string;
    step_order: number;
    step_description: string;
    user_message: string;
    tool_calls: ToolCallEvent[];
    ai_output: string;
    input_tokens: number;
    output_tokens: number;
    total_tokens: number;
    latency_ms: number;
    llm_judge_scores: Record<string, number>;
    assertion_results: AssertionResult[];
    status: EvalStepStatus;
    error_message?: string;
  };

  /** GET /runs/:rid 响应（resultWithSteps：result 内嵌 steps） */
  type EvalRunDetail = {
    run: EvalRun;
    results: (EvalRunResult & { steps: EvalStepResult[] })[];
  };

  /** GET /runs 列表响应 */
  type EvalRunListResponse = {
    items: EvalRun[];
    total: number;
    page: number;
    page_size: number;
  };

  /** 场景列表响应（gin.H{items}） */
  type EvalScenarioListResponse = {
    items: EvalScenario[];
  };

  /** 模板列表响应（gin.H{items}） */
  type EvalTemplateListResponse = {
    items: EvalTemplate[];
  };

  /** 场景创建/更新请求体（scenarioRequest） */
  type EvalScenarioRequest = {
    name: string;
    description?: string;
    var_sets?: Record<string, unknown>[];
    steps: StepDef[];
    eval_config?: Record<string, unknown>;
  };

  /** POST /scenarios/:sid/runs 响应 */
  type EvalRunStartResponse = {
    eval_run_id: string;
  };

  /** POST /runs/:rid/share 响应 */
  type EvalShareCreateResponse = {
    share_token: string;
    share_url: string;
    expires_at: string;
  };

  /** 分享链接 DTO（eval.ShareLinkDTO，公开端点返回 run+results+steps） */
  type EvalShareReport = {
    run: EvalRun;
    results: EvalRunResult[];
    steps: EvalStepResult[];
  };

  /** 对比摘要（eval.RunSummary） */
  type EvalRunSummary = {
    pass_rate: number;
    total_tokens: number;
    duration_ms: number;
    tool_accuracy: number;
    judge_score_avg: number;
  };

  /** 对比差异（eval.SummaryDiff，B - A） */
  type EvalSummaryDiff = {
    pass_rate_diff: number;
    total_tokens_diff: number;
    duration_ms_diff: number;
    tool_accuracy_diff: number;
    judge_score_avg_diff: number;
  };

  /** 对比建议（eval.Suggestion*） */
  type EvalSuggestion =
    | 'recommended_to_switch'
    | 'neutral'
    | 'not_recommended';

  /** 单 test_case 对齐（eval.TestCaseDiff） */
  type EvalTestCaseDiff = {
    test_index: number;
    status_a: string;
    status_b: string;
    tokens_a: number;
    tokens_b: number;
  };

  /** 对比结果（eval.Comparison） */
  type EvalComparison = {
    comparison_id: string;
    summary: EvalSummaryDiff;
    suggestion: EvalSuggestion;
    test_cases_diff: EvalTestCaseDiff[];
  };

  /** eval 进度 SSE 事件（eval.Progress* 类型） */
  type EvalProgressEvent = {
    event:
      | 'started'
      | 'test_case_started'
      | 'step_started'
      | 'step_completed'
      | 'test_case_completed'
      | 'completed'
      | 'error';
    data: Record<string, unknown>;
  };


  // --- 通用 ----------------------------------------------------------------

  /** SSE run 事件（沙盒 / 外部执行流） */
  type RunEvent = {
    event:
      | 'message'
      | 'thinking'
      | 'tool_call'
      | 'tool_result'
      | 'error'
      | 'done'
      | 'heartbeat';
    data: {
      run_id: string;
      thread_id: string;
      content?: string;
      tool_name?: string;
      tool_input?: unknown;
      tool_output?: unknown;
      error?: string;
      /** Token 用量 */
      usage?: {
        prompt_tokens: number;
        completion_tokens: number;
        total_tokens: number;
      };
    };
    id?: string;
  };

  /** 统一错误响应体（后端 httperr 中间件产出） */
  type ErrorResponse = {
    error: string;
    message: string;
    request_id?: string;
    details?: unknown;
  };
}
