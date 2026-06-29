import { describe, it, expect, vi, beforeEach } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen } from '@testing-library/react';
import AgentCard from './AgentCard';
import { t } from '@/locales/zh-CN';

const push = vi.fn();
vi.mock('@umijs/max', () => ({
  history: { push: (...args: unknown[]) => push(...args) },
}));

const baseAgent: API.Agent = {
  agent_id: 'a1',
  name: '客服机器人',
  description: '处理用户咨询',
  soul: '',
  avatar: '',
  model_name: 'claude-sonnet-4-5',
  model_name_display: 'claude-sonnet-4-5',
  tool_groups: [],
  tool_groups_all: false,
  thinking_enabled: false,
  reasoning_effort: '',
  status: 'published',
  team_id: 't1',
  team_name: '团队 A',
  visibility: 'public',
  subagent_enabled: false,
  max_concurrent_subagents: 0,
  extra_config: {},
  created_by: 'u1',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-02T00:00:00Z',
};

describe('AgentCard', () => {
  beforeEach(() => push.mockClear());

  it('渲染名称 + published 状态 + public 可见性', () => {
    render(<AgentCard agent={baseAgent} />);
    expect(screen.getByText('客服机器人')).toBeInTheDocument();
    expect(screen.getByText(t.status.published)).toBeInTheDocument();
    expect(screen.getByText(t.visibility.public)).toBeInTheDocument();
  });

  it('draft 状态渲染草稿徽章', () => {
    render(<AgentCard agent={{ ...baseAgent, status: 'draft' }} />);
    expect(screen.getByText(t.status.draft)).toBeInTheDocument();
  });

  it('disabled 状态渲染已禁用徽章', () => {
    render(<AgentCard agent={{ ...baseAgent, status: 'disabled' }} />);
    expect(screen.getByText(t.status.disabled)).toBeInTheDocument();
  });

  it('archived 状态渲染已归档徽章', () => {
    render(<AgentCard agent={{ ...baseAgent, status: 'archived' }} />);
    expect(screen.getByText(t.status.archived)).toBeInTheDocument();
  });

  it('点击卡片跳 /agents/:name', () => {
    const { container } = render(<AgentCard agent={baseAgent} />);
    const card = container.querySelector('.ant-card')!;
    card.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    expect(push).toHaveBeenCalledWith('/agents/客服机器人');
  });
});
