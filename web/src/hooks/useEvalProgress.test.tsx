import { describe, it, expect, beforeEach, vi } from 'vitest';
import { render, act } from '@testing-library/react';
import React from 'react';
import { useEvalProgress } from './useEvalProgress';

// useEvalProgress 从 @/utils/jwt 读 getJWT，mock 它
vi.mock('@/utils/jwt', () => ({
  getJWT: () => 'test-jwt-token',
}));

/** 构造一个可控的 ReadableStream，按 chunks 依次推送。 */
function makeChunkedStream(chunks: string[]): ReadableStream<Uint8Array> {
  const encoder = new TextEncoder();
  return new ReadableStream<Uint8Array>({
    start(controller) {
      for (const c of chunks) controller.enqueue(encoder.encode(c));
      controller.close();
    },
  });
}

/** 构造 fetch mock，返回给定 SSE chunks 流。 */
function mockFetchStream(chunks: string[], ok = true) {
  const fetchMock = vi.fn().mockResolvedValue({
    ok,
    body: makeChunkedStream(chunks),
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function renderHook<T>(hookFn: () => T): {
  result: { current: T };
  unmount: () => void;
} {
  const result: { current: T } = {} as { current: T };
  const Probe: React.FC = () => {
    result.current = hookFn();
    return null;
  };
  const utils = render(<Probe />);
  return {
    result,
    unmount: utils.unmount,
  };
}

describe('useEvalProgress', () => {
  beforeEach(() => {
    vi.unstubAllGlobals();
  });

  it('url 为 null 时不建连，status=idle', () => {
    const { result } = renderHook(() => useEvalProgress(null));
    expect(result.current.status).toBe('idle');
    expect(result.current.events).toEqual([]);
  });

  it('enabled=false 时不建连', () => {
    const { result } = renderHook(() =>
      useEvalProgress('/api/events', { enabled: false }),
    );
    expect(result.current.status).toBe('idle');
  });

  it('建连后解析多帧，更新 events + completedCases + progress', async () => {
    const chunks = [
      'event: started\ndata: {"total":2}\n\n',
      'event: test_case_completed\ndata: {"index":0}\n\n',
      'event: test_case_completed\ndata: {"index":1}\n\n',
      'event: completed\ndata: {"pass_rate":1.0,"total_tokens":100}\n\n',
    ];
    mockFetchStream(chunks);

    const { result } = renderHook(() =>
      useEvalProgress('/api/events', { totalTestCases: 2 }),
    );

    // 等 fetch + stream 读完成
    await act(async () => {
      await new Promise<void>((r) => { setTimeout(r, 50); });
    });

    expect(result.current.events).toHaveLength(4);
    expect(result.current.events[0]?.event).toBe('started');
    expect(result.current.completedCases).toBe(2);
    expect(result.current.progress).toBe(100);
    expect(result.current.status).toBe('closed');
    expect(result.current.summary).toEqual({
      pass_rate: 1.0,
      total_tokens: 100,
    });
  });

  it('心跳注释行不产生事件帧', async () => {
    const chunks = [
      ': heartbeat\n\n',
      'event: started\ndata: {}\n\n',
    ];
    mockFetchStream(chunks);

    const { result } = renderHook(() => useEvalProgress('/api/events'));
    await act(async () => {
      await new Promise<void>((r) => { setTimeout(r, 50); });
    });

    expect(result.current.events).toHaveLength(1);
    expect(result.current.events[0]?.event).toBe('started');
  });

  it('半帧跨 chunk 拼接正确', async () => {
    const chunks = [
      'event: step_compl', // 半帧
      'eted\ndata: {"ok":true}\n\n',
    ];
    mockFetchStream(chunks);

    const { result } = renderHook(() => useEvalProgress('/api/events'));
    await act(async () => {
      await new Promise<void>((r) => { setTimeout(r, 50); });
    });

    expect(result.current.events).toHaveLength(1);
    expect(result.current.events[0]?.event).toBe('step_completed');
  });

  it('fetch 返回 !ok 时 status=error', async () => {
    mockFetchStream([], false);
    const { result } = renderHook(() => useEvalProgress('/api/events'));
    await act(async () => {
      await new Promise<void>((r) => { setTimeout(r, 50); });
    });
    expect(result.current.status).toBe('error');
  });

  it('error 事件帧设置 summary 并关闭', async () => {
    const chunks = ['event: error\ndata: {"message":"boom"}\n\n'];
    mockFetchStream(chunks);
    const { result } = renderHook(() => useEvalProgress('/api/events'));
    await act(async () => {
      await new Promise<void>((r) => { setTimeout(r, 50); });
    });
    expect(result.current.events).toHaveLength(1);
    expect(result.current.status).toBe('closed');
    expect(result.current.summary).toEqual({ message: 'boom' });
  });

  it('JWT 通过 Authorization header 注入', async () => {
    const fetchMock = mockFetchStream([
      'event: started\ndata: {}\n\n',
    ]);
    renderHook(() => useEvalProgress('/api/events'));
    await act(async () => {
      await new Promise<void>((r) => { setTimeout(r, 20); });
    });
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/events',
      expect.objectContaining({
        headers: expect.objectContaining({
          Authorization: 'Bearer test-jwt-token',
        }),
      }),
    );
  });
});
