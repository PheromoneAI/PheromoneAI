import { describe, it, expect, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen } from '@testing-library/react';
import React from 'react';
import { App } from 'antd';
import CreateTeamModal from './CreateTeamModal';

// mock useCreateTeam：记录 mutate 调用
const mutate = vi.fn();
const mutateAsync = vi.fn(async (v: API.CreateTeamRequest) => ({ ...v, team_id: 'new-1' } as API.Team));
vi.mock('@/services/api/team', () => ({
  useCreateTeam: () => ({ mutate, mutateAsync, isPending: false }),
}));

vi.mock('@umijs/max', () => ({}));

// 包一层 App 提供 message 上下文
function wrap(ui: React.ReactNode) {
  return <App>{ui}</App>;
}

describe('CreateTeamModal', () => {
  it('open 时主区渲染 name 字段，高级选项默认收起', () => {
    render(
      wrap(
        <CreateTeamModal open onOpenChange={() => {}} onSuccess={() => {}} />,
      ),
    );
    expect(screen.getByText('名称')).toBeInTheDocument();
    // 高级选项默认收起：description / avatar 字段不可见
    expect(screen.queryByText('描述')).not.toBeInTheDocument();
    expect(screen.queryByText('头像')).not.toBeInTheDocument();
  });

  it('主区渲染 name 输入控件（折叠区 description/avatar 不渲染 input）', () => {
    render(
      wrap(
        <CreateTeamModal open onOpenChange={() => {}} onSuccess={() => {}} />,
      ),
    );
    // ModalForm 渲染到 document.body（portal），用 screen 查全局
    const inputs = document.body.querySelectorAll('input');
    const textareas = document.body.querySelectorAll('textarea');
    // 折叠态：仅 name 一个 input，无 textarea（description 在折叠区内）
    expect(inputs.length).toBeGreaterThanOrEqual(1); // name
    expect(textareas.length).toBe(0);
  });
});
