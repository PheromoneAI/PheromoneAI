import { describe, it, expect, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen, waitFor } from '@testing-library/react';
import React from 'react';
import { App } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import TeamList from './index';

// 页面集成测试：mock service hooks 模拟 API 返回，验证 TeamList 渲染卡片。
// （项目未引入 msw；用 vi.mock hook 等价覆盖"模拟 API 测页面集成"意图。）

const teams: API.Team[] = [
  {
    team_id: 't1',
    name: '团队一',
    description: 'desc1',
    avatar: '',
    member_count: 2,
    agent_count: 1,
    role: 'owner',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
  {
    team_id: 't2',
    name: '团队二',
    description: 'desc2',
    avatar: '',
    member_count: 4,
    agent_count: 0,
    role: 'member',
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
  },
];

vi.mock('@/services/api/team', () => ({
  useTeamList: () => ({ data: teams, isLoading: false }),
  useCreateTeam: () => ({ mutate: vi.fn(), mutateAsync: vi.fn(), isPending: false }),
}));

vi.mock('@umijs/max', () => ({
  history: { push: vi.fn() },
  useModel: () => ({ initialState: {} }),
}));

function wrap(ui: React.ReactNode) {
  const qc = new QueryClient();
  return (
    <QueryClientProvider client={qc}>
      <App>{ui}</App>
    </QueryClientProvider>
  );
}

describe('TeamList 页集成', () => {
  it('渲染所有 Team 卡片 + 创建按钮', async () => {
    render(wrap(<TeamList />));
    await waitFor(() => {
      expect(screen.getByText('团队一')).toBeInTheDocument();
      expect(screen.getByText('团队二')).toBeInTheDocument();
    });
    // 顶部「创建 Team」按钮
    expect(screen.getByText('创建 Team')).toBeInTheDocument();
  });

  it('渲染成员/Agent 统计', async () => {
    render(wrap(<TeamList />));
    await waitFor(() => {
      expect(screen.getByText(/2 成员/)).toBeInTheDocument();
      expect(screen.getByText(/1 Agents/)).toBeInTheDocument();
    });
  });
});
