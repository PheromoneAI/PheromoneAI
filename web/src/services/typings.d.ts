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
    tool_groups: string[];
    tool_groups_all: boolean;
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
    /** 首次发布一次性字段 */
    secret_key?: string;
    default_bearer_token?: string;
    display_once?: boolean;
  };

  /** GET /api/teams/:tid/agents 响应（AgentListResponse） */
  type AgentListResponse = {
    items: Agent[];
    total: number;
    page: number;
    page_size: number;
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
