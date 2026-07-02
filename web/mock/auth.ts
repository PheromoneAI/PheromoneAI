import { defineMock } from '@umijs/max';

/**
 * Mock：/api/auth/me
 *
 * 开发时无后端也能跑前端。生产构建（max build）默认不打 mock 目录。
 * 后续 web proposal 按模块增量加 mock 文件。
 */
export default defineMock({
  'GET /api/auth/me': {
    user_id: 'mock-user-001',
    username: 'demo',
    display_name: '演示用户',
    avatar_url: 'https://api.dicebear.com/7.x/initials/svg?seed=Demo',
    email: 'demo@pheromoneai.dev',
    is_platform_admin: true,
    current_team_id: 'mock-team-001',
    current_team_role: 'owner',
  },
});
