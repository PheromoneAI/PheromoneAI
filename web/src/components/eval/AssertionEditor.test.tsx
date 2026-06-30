import { describe, it, expect, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import AssertionEditor from './AssertionEditor';
import { ASSERTION_TYPES, ASSERTION_TYPE_MAP } from './constants';

describe('AssertionEditor', () => {
  it('tool_called 类型渲染 tool_name 字段', () => {
    render(
      <AssertionEditor
        assertion={{ type: 'tool_called', config: { tool_name: 'search' } }}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByDisplayValue('search')).toBeInTheDocument();
    expect(screen.getByText('工具名')).toBeInTheDocument();
  });

  it('llm_judge 类型渲染 criteria + threshold 字段', () => {
    render(
      <AssertionEditor
        assertion={{ type: 'llm_judge', config: { criteria: '礼貌', threshold: 0.8 } }}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByDisplayValue('礼貌')).toBeInTheDocument();
    expect(screen.getByText('阈值')).toBeInTheDocument();
  });

  it('is_json 类型无 config 字段（仅 type 下拉）', () => {
    render(
      <AssertionEditor
        assertion={{ type: 'is_json', config: {} }}
        onChange={vi.fn()}
      />,
    );
    expect(screen.queryByText('工具名')).not.toBeInTheDocument();
    expect(screen.queryByText('文本')).not.toBeInTheDocument();
  });

  it('编辑 config 字段触发 onChange 更新对应 key', () => {
    const onChange = vi.fn();
    const { container } = render(
      <AssertionEditor
        assertion={{ type: 'text_contains', config: { text: '' } }}
        onChange={onChange}
      />,
    );
    // text_contains 仅一个 string 字段（text），取 antd Input（.ant-input）
    const input = container.querySelector('input.ant-input') as HTMLInputElement;
    fireEvent.change(input, { target: { value: '新文本' } });
    expect(onChange).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'text_contains',
        config: expect.objectContaining({ text: '新文本' }),
      }),
    );
  });

  it('17 种断言类型均有元数据（类型驱动完整性）', () => {
    expect(ASSERTION_TYPES).toHaveLength(17);
    // 5 LLM-judge
    const llm = ASSERTION_TYPES.filter((m) => m.llm);
    expect(llm.map((m) => m.type)).toEqual([
      'llm_judge',
      'similarity',
      'factuality',
      'soul_compliance',
      'refusal_check',
    ]);
  });

  it('切换 type 后 AssertionEditor 能渲染新类型的字段', () => {
    // 间接验证：用 text_regex 类型渲染应出 pattern 字段
    const { rerender } = render(
      <AssertionEditor
        assertion={{ type: 'text_regex', config: { pattern: '\\d+' } }}
        onChange={vi.fn()}
      />,
    );
    expect(screen.getByDisplayValue('\\d+')).toBeInTheDocument();
    expect(screen.getByText('正则表达式')).toBeInTheDocument();

    // 切到 token_max
    rerender(
      <AssertionEditor
        assertion={{ type: 'token_max', config: { tokens: 100 } }}
        onChange={vi.fn()}
      />,
    );
    expect(screen.queryByText('正则表达式')).not.toBeInTheDocument();
    expect(ASSERTION_TYPE_MAP['token_max']).toBeDefined();
  });
});
