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
    /** 已关联 Skill 名（agent_skills） */
    skills?: string[];
    /** 已关联 MCP server 名（agent_mcp_servers） */
    mcp_servers?: string[];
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

  // --- Skill / MCP（CapabilitiesSelector 数据源）--------------------------

  /** GET /api/skills 列表项（plugin.SkillResponse） */
  type Skill = {
    skill_id: string;
    name: string;
    description: string;
    version: string;
    source: string;
    allowed_tools: string[];
    enabled: boolean;
  };

  /** GET /api/mcp-servers 列表项（plugin.MCPServerResponse） */
  type MCPServer = {
    mcp_server_id: string;
    name: string;
    description: string;
    transport_type: string;
    enabled: boolean;
  };

  /** GET /api/skills | /api/mcp-servers 响应（gin.H{items,total}） */
  type CapabilityListResponse<T> = {
    items: T[];
    total: number;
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
