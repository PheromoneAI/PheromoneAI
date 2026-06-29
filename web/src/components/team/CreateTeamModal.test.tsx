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
  it('open 时渲染 name / description / avatar 字段', () => {
    render(
      wrap(
        <CreateTeamModal open onOpenChange={() => {}} onSuccess={() => {}} />,
      ),
    );
    expect(screen.getByText('名称')).toBeInTheDocument();
    expect(screen.getByText('描述')).toBeInTheDocument();
    expect(screen.getByText('头像 URL')).toBeInTheDocument();
  });

  it('渲染 name / description / avatar 三个输入控件', () => {
    render(
      wrap(
        <CreateTeamModal open onOpenChange={() => {}} onSuccess={() => {}} />,
      ),
    );
    // ModalForm 渲染到 document.body（portal），用 screen 查全局
    const inputs = document.body.querySelectorAll('input');
    const textareas = document.body.querySelectorAll('textarea');
    expect(inputs.length).toBeGreaterThanOrEqual(2); // name + avatar
    expect(textareas.length).toBeGreaterThanOrEqual(1); // description
  });
});
