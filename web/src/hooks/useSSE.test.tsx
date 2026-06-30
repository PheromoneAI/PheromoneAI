import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { render, act } from '@testing-library/react';
import React from 'react';
import { useSSE } from './useSSE';
import { MockEventSource } from '@/test/mockEventSource';

// useSSE 从 @/utils/jwt 读 getJWT，mock 它返回固定 token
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

describe('useSSE', () => {
  beforeEach(() => {
    MockEventSource.reset();
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('url 为 null 时不建连，status 为 idle', () => {
    const { result } = renderHook(() => useSSE(null));
    expect(result.current.status).toBe('idle');
    expect(result.current.events).toEqual([]);
    expect(MockEventSource.instances).toHaveLength(0);
  });

  it('enabled=false 时不建连', () => {
    const { result } = renderHook(() =>
      useSSE('/api/events', { enabled: false }),
    );
    expect(result.current.status).toBe('idle');
    expect(MockEventSource.instances).toHaveLength(0);
  });

  it('建连后 status=connecting，onopen 后 status=open', () => {
    const { result } = renderHook(() => useSSE('/api/events'));
    expect(result.current.status).toBe('connecting');
    expect(MockEventSource.instances).toHaveLength(1);

    act(() => {
      MockEventSource.instances[0]!.emitOpen();
    });
    expect(result.current.status).toBe('open');
  });

  it('收到 message 事件累积到 events 并触发 onEvent', () => {
    const onEvent = vi.fn();
    const { result } = renderHook(() =>
      useSSE<{ text: string }>('/api/events', { onEvent }),
    );

    act(() => {
      MockEventSource.instances[0]!.emitOpen();
      MockEventSource.instances[0]!.emitMessage(JSON.stringify({ text: 'hello' }));
      MockEventSource.instances[0]!.emitMessage(JSON.stringify({ text: 'world' }));
    });

    expect(result.current.events).toHaveLength(2);
    expect(result.current.events[0]).toEqual({ text: 'hello' });
    expect(result.current.events[1]).toEqual({ text: 'world' });
    expect(onEvent).toHaveBeenCalledTimes(2);
    expect(onEvent).toHaveBeenLastCalledWith({ text: 'world' });
  });

  it('非 JSON 数据原样透传', () => {
    const { result } = renderHook(() => useSSE<string>('/api/events'));
    act(() => {
      MockEventSource.instances[0]!.emitMessage('plain-text-heartbeat');
    });
    expect(result.current.events).toEqual(['plain-text-heartbeat']);
  });

  it('JWT 通过 query string 传递', () => {
    renderHook(() => useSSE('/api/events'));
    const url = MockEventSource.instances[0]!.url;
    expect(url).toContain('token=test-jwt-token');
  });

  it('URL 已有 query 时用 & 拼接 token', () => {
    renderHook(() => useSSE('/api/events?thread_id=t1'));
    const url = MockEventSource.instances[0]!.url;
    expect(url).toContain('?thread_id=t1&token=test-jwt-token');
  });

  it('error 事件触发 onError 并置 status=error', () => {
    const onError = vi.fn();
    const { result } = renderHook(() =>
      useSSE('/api/events', { onError }),
    );
    act(() => {
      MockEventSource.instances[0]!.emitError();
    });
    expect(result.current.status).toBe('error');
    expect(onError).toHaveBeenCalledTimes(1);
  });

  it('close() 关闭连接并置 status=closed', () => {
    const { result } = renderHook(() => useSSE('/api/events'));
    act(() => {
      result.current.close();
    });
    expect(result.current.status).toBe('closed');
    expect(MockEventSource.instances[0]!.readyState).toBe(MockEventSource.CLOSED);
  });

  it('unmount 时自动 close 连接（cleanup）', () => {
    const { unmount } = renderHook(() => useSSE('/api/events'));
    const es = MockEventSource.instances[0]!;
    const closeSpy = vi.spyOn(es, 'close');
    unmount();
    expect(closeSpy).toHaveBeenCalled();
  });
});
