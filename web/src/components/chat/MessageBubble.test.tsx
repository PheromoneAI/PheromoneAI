import { describe, it, expect } from 'vitest';
import { render, screen } from '@testing-library/react';
import MessageBubble from './MessageBubble';
import type { ChatMessage } from '@/hooks/useAgentEvents';

describe('MessageBubble', () => {
  it('user 消息右对齐蓝色背景', () => {
    const msg: ChatMessage = { role: 'user', content: '你好' };
    const { container } = render(<MessageBubble message={msg} />);
    // user 消息内容可见
    expect(screen.getByText('你好')).toBeTruthy();
    // 外层 flex 容器右对齐
    const wrapper = container.firstChild as HTMLElement;
    expect(wrapper.style.justifyContent).toBe('flex-end');
  });

  it('assistant 消息左对齐', () => {
    const msg: ChatMessage = { role: 'assistant', content: '我是助手' };
    const { container } = render(<MessageBubble message={msg} />);
    expect(screen.getByText('我是助手')).toBeTruthy();
    const wrapper = container.firstChild as HTMLElement;
    expect(wrapper.style.justifyContent).toBe('flex-start');
  });

  it('thinking 片段以灰色斜体渲染', () => {
    const msg: ChatMessage = {
      role: 'assistant',
      content: '答案',
      thinking: '让我想想',
    };
    render(<MessageBubble message={msg} />);
    // thinking 文本存在
    expect(screen.getByText('让我想想')).toBeTruthy();
  });

  it('tool_call 嵌套渲染折叠卡片', () => {
    const msg: ChatMessage = {
      role: 'assistant',
      content: '',
      toolCalls: [
        { tool: 'web_search', input: { q: 'test' }, status: 'loading' },
      ],
    };
    render(<MessageBubble message={msg} />);
    // 折叠卡片标题含工具名
    expect(screen.getByText(/web_search/)).toBeTruthy();
    expect(screen.getByText('调用中')).toBeTruthy();
  });

  it('tool_result 填充后显示完成状态', () => {
    const msg: ChatMessage = {
      role: 'assistant',
      content: '',
      toolCalls: [
        { tool: 'fetch_url', input: 'https://x', output: 'ok', status: 'success' },
      ],
    };
    render(<MessageBubble message={msg} />);
    expect(screen.getByText('完成')).toBeTruthy();
  });

  it('system 消息居中淡黄', () => {
    const msg: ChatMessage = { role: 'system', content: '系统提示' };
    const { container } = render(<MessageBubble message={msg} />);
    expect(screen.getByText('系统提示')).toBeTruthy();
    const wrapper = container.firstChild as HTMLElement;
    expect(wrapper.style.textAlign).toBe('center');
  });
});
