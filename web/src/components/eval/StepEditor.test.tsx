import { describe, it, expect, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import StepEditor from './StepEditor';

const baseStep: API.StepDef = {
  order: 0,
  description: '',
  user_message: '翻译 {{text}}',
  assertions: [],
};

const noop = () => {};

describe('StepEditor', () => {
  it('渲染用户消息文本框 + 占位符提示', () => {
    render(
      <StepEditor
        step={baseStep}
        index={0}
        total={1}
        onChange={noop}
        onRemove={noop}
        onMoveUp={noop}
        onMoveDown={noop}
      />,
    );
    expect(screen.getByDisplayValue('翻译 {{text}}')).toBeInTheDocument();
  });

  it('点击添加断言 → onChange 带新增 assertion', () => {
    const onChange = vi.fn();
    render(
      <StepEditor
        step={baseStep}
        index={0}
        total={1}
        onChange={onChange}
        onRemove={noop}
        onMoveUp={noop}
        onMoveDown={noop}
      />,
    );
    // 两个「添加断言」按钮（标题 + 底部），点第一个
    const addBtns = screen.getAllByText('添加断言');
    fireEvent.click(addBtns[1]!); // 底部 Button
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({
        assertions: expect.arrayContaining([
          expect.objectContaining({ type: 'text_contains' }),
        ]),
      }),
    );
  });

  it('编辑用户消息触发 onChange', () => {
    const onChange = vi.fn();
    render(
      <StepEditor
        step={baseStep}
        index={0}
        total={1}
        onChange={onChange}
        onRemove={noop}
        onMoveUp={noop}
        onMoveDown={noop}
      />,
    );
    const textarea = screen.getByDisplayValue('翻译 {{text}}');
    fireEvent.change(textarea, { target: { value: '新消息' } });
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({ user_message: '新消息' }),
    );
  });

  it('第一个步骤上移按钮禁用', () => {
    render(
      <StepEditor
        step={baseStep}
        index={0}
        total={2}
        onChange={noop}
        onRemove={noop}
        onMoveUp={noop}
        onMoveDown={noop}
      />,
    );
    const upBtn = screen.getAllByRole('button')[0]!;
    expect(upBtn).toBeDisabled();
  });

  it('非首步骤上移按钮可用', () => {
    render(
      <StepEditor
        step={baseStep}
        index={1}
        total={2}
        onChange={noop}
        onRemove={noop}
        onMoveUp={noop}
        onMoveDown={noop}
      />,
    );
    const upBtn = screen.getAllByRole('button')[0]!;
    expect(upBtn).not.toBeDisabled();
  });
});
