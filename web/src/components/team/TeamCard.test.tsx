import { describe, it, expect, vi, beforeEach } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen } from '@testing-library/react';
import TeamCard from './TeamCard';

// history.push 会被调用，mock 掉
const push = vi.fn();
vi.mock('@umijs/max', () => ({
  history: { push: (...args: unknown[]) => push(...args) },
}));

const baseTeam: API.Team = {
  team_id: 't1',
  name: '团队 A',
  description: '这是一个用于测试的团队描述，长度超过六十个字符时会触发截断逻辑展示省略号结尾',
  avatar: '',
  member_count: 5,
  agent_count: 3,
  role: 'owner',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-02T00:00:00Z',
};

describe('TeamCard', () => {
  beforeEach(() => {
    push.mockClear();
  });

  it('渲染名称、角色 Tag 与统计', () => {
    render(<TeamCard team={baseTeam} />);
    expect(screen.getByText('团队 A')).toBeInTheDocument();
    expect(screen.getByText('Owner')).toBeInTheDocument();
    expect(screen.getByText(/5 成员/)).toBeInTheDocument();
    expect(screen.getByText(/3 Agents/)).toBeInTheDocument();
  });

  it('owner/admin 渲染操作下拉（MoreOutlined）', () => {
    const { container } = render(<TeamCard team={baseTeam} />);
    // 操作图标用 anticon-more
    expect(container.querySelector('.anticon-more')).not.toBeNull();
  });

  it('member 角色不渲染操作下拉', () => {
    const { container } = render(
      <TeamCard team={{ ...baseTeam, role: 'member' }} />,
    );
    expect(container.querySelector('.anticon-more')).toBeNull();
  });

  it('点击卡片跳 /teams/:team_id', () => {
    const { container } = render(<TeamCard team={baseTeam} />);
    const card = container.querySelector('.ant-card')!;
    card.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    expect(push).toHaveBeenCalledWith('/teams/t1');
  });
});
