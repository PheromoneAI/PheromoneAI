/**
 * 与后端对齐的 API 类型定义。
 *
 * 后端契约见 openspec/ARCHITECTURE.md 路由归属表 + 各 schema proposal。
 * 后续 web proposal 在 services/{module}/ 增加 typings + 请求函数。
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

  /** Team 实体（/api/teams） */
  type Team = {
    team_id: string;
    name: string;
    slug: string;
    description?: string;
    avatar_url?: string;
    visibility: 'private' | 'public';
    member_count: number;
    agent_count: number;
    created_at: string;
    updated_at: string;
  };

  /** Agent 实体（/api/agents/:name） */
  type Agent = {
    agent_id: string;
    team_id: string;
    name: string;
    display_name: string;
    description?: string;
    visibility: 'private' | 'public';
    status: 'draft' | 'published' | 'disabled' | 'archived';
    soul?: string;
    model_id?: string;
    created_by: string;
    created_at: string;
    updated_at: string;
  };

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
