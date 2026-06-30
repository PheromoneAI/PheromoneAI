import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, act } from '@testing-library/react';
import React from 'react';
import { useSSE } from './useSSE';
import { MockEventSource } from '@/test/mockEventSource';

vi.mock('@/utils/jwt', () => ({
  getJWT: () => 'test-jwt-token',
  setJWT: vi.fn(),
}));

function renderHook<T>(hookFn: () => T): { result: { current: T }; unmount: () => void } {
  const result: { current: T } = {} as { current: T };
  const Probe: React.FC = () => {
    result.current = hookFn();
    return null;
  };
  const { unmount } = render(<Probe />);
  return { result, unmount };
}

describe('useSSE named events', () => {
  beforeEach(() => {
    MockEventSource.reset();
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('具名事件包装成 {event, data, id} 累积（沙盒 token/thinking/end 场景）', () => {
    const { result } = renderHook(() =>
      useSSE<{ event: string; data: unknown; id?: string }>('/api/agents/x/sandbox/runs/stream', {
        events: ['pending', 'token', 'thinking', 'end'],
      }),
    );
    expect(MockEventSource.instances).toHaveLength(1);

    act(() => {
      const es = MockEventSource.instances[0]!;
      es.emitOpen();
      // 模拟后端 SSE 具名帧（FormatSSEFrame: event: token\ndata: {...}）
      es.emitNamed('pending', JSON.stringify({ run_id: 'run-1' }));
      es.emitNamed('token', JSON.stringify({ content: 'hel' }));
      es.emitNamed('token', JSON.stringify({ content: 'lo' }));
      es.emitNamed('thinking', JSON.stringify({ content: 'hmm' }));
      es.emitNamed('end', JSON.stringify({ status: 'success', total_tokens: 5 }));
    });

    expect(result.current.events).toHaveLength(5);
    expect(result.current.events[0]).toEqual({ event: 'pending', data: { run_id: 'run-1' }, id: undefined });
    expect(result.current.events[1]).toEqual({ event: 'token', data: { content: 'hel' }, id: undefined });
    expect(result.current.events[4]!.event).toBe('end');
    expect((result.current.events[4]!.data as { total_tokens: number }).total_tokens).toBe(5);
  });

  it('未订阅的具名事件被忽略（不累积）', () => {
    const { result } = renderHook(() =>
      useSSE<{ event: string; data: unknown }>('/api/events', { events: ['token'] }),
    );
    act(() => {
      const es = MockEventSource.instances[0]!;
      es.emitOpen();
      es.emitNamed('tool_call', JSON.stringify({ tool: 'x' })); // 未订阅
      es.emitNamed('token', JSON.stringify({ content: 'a' }));
    });
    expect(result.current.events).toHaveLength(1);
    expect(result.current.events[0]!.event).toBe('token');
  });

  it('无 events 参数时走默认 onmessage（向后兼容）', () => {
    const { result } = renderHook(() => useSSE<{ text: string }>('/api/events'));
    act(() => {
      const es = MockEventSource.instances[0]!;
      es.emitOpen();
      es.emitMessage(JSON.stringify({ text: 'hi' }));
    });
    expect(result.current.events).toEqual([{ text: 'hi' }]);
  });
});
