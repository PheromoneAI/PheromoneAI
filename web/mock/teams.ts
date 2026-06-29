import { defineMock } from '@umijs/max';

/**
 * Mock：Team / Onboarding 相关接口（开发态无后端时用）。
 *
 * 生产构建（max build）默认不打 mock 目录。
 * 字段对齐后端 internal/team/types.go DTO。
 */

const now = new Date().toISOString();

const teams: API.Team[] = [
  {
    team_id: 'mock-team-001',
    name: '演示团队',
    description: '用于本地开发预览的示例团队',
    avatar: '',
    member_count: 3,
    agent_count: 2,
    role: 'owner',
    created_at: now,
    updated_at: now,
  },
  {
    team_id: 'mock-team-002',
    name: '协作团队',
    description: '另一个 Team，角色为 member',
    avatar: '',
    member_count: 8,
    agent_count: 5,
    role: 'member',
    created_at: now,
    updated_at: now,
  },
];

const members: API.Member[] = [
  {
    user_id: 'mock-user-001',
    display_name: '演示用户',
    avatar: '',
    role: 'owner',
    joined_at: now,
  },
];

const models: API.TeamModel[] = [
  {
    id: 'mock-model-001',
    team_id: 'mock-team-001',
    name: '主力模型',
    provider: 'anthropic',
    model_name: 'claude-sonnet-4-5',
    api_base_url: '',
    api_key_preview: 'sk-ant-***',
    default_max_tokens: 4096,
    default_temperature: 1,
    default_top_p: 0,
    rate_limit_per_min: 0,
    max_tokens_per_day: 0,
    enabled: true,
    created_at: now,
    updated_at: now,
  },
];

export default defineMock({
  'GET /api/onboarding': () => ({
    has_team: true,
    team_count: teams.length,
    suggestion: 'ready',
  }),

  'GET /api/teams': () => ({
    items: teams,
    total: teams.length,
    page: 1,
    page_size: teams.length,
  }),

  'GET /api/teams/:tid': (req, res) => {
    const team = teams.find((t) => t.team_id === req.params.tid);
    if (!team) {
      res.status(404).json({ error: 'team_not_found', message: 'team not found' });
      return;
    }
    res.json(team);
  },

  'POST /api/teams': (req, res) => {
    const id = `mock-team-${Date.now()}`;
    const team: API.Team = {
      team_id: id,
      name: req.body.name,
      description: req.body.description ?? '',
      avatar: req.body.avatar ?? '',
      member_count: 1,
      agent_count: 0,
      role: 'owner',
      created_at: now,
      updated_at: now,
    };
    teams.push(team);
    res.status(201).json(team);
  },

  'GET /api/teams/:tid/members': () => ({
    items: members,
    total: members.length,
  }),

  'GET /api/teams/:tid/agents': () => ({
    items: [],
    total: 0,
    page: 1,
    page_size: 20,
  }),

  'GET /api/teams/:tid/models': () => ({
    items: models,
    total: models.length,
  }),

  'GET /api/admin/teams': () => ({
    items: teams,
    total: teams.length,
    page: 1,
    page_size: 20,
  }),
});
