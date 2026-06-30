import { useCallback, useEffect, useRef, useState } from 'react';
import { getJWT } from '@/utils/jwt';
import { parseSSEBuffer, type SSEFrame } from './parseEvalSSE';

/**
 * useEvalProgress — 订阅评估运行进度 SSE。
 *
 * 与沙盒 useSSE 的区别：eval SSE 端点在 admin JWT 组，后端 JWT 中间件只读
 * Authorization: Bearer header（internal/httpserver/middleware/auth.go），不读
 * query token。EventSource 无法带自定义 header，故这里用 fetch + ReadableStream
 * 自行注入 JWT + 解析 SSE 帧。
 *
 * 后端端点：GET /api/agents/:name/eval/runs/:rid/events
 * - 已终态 run：合成一条 completed 帧后关闭
 * - 运行中：SUBSCRIBE eval:{rid}:progress，15s 心跳（`: heartbeat` 注释行）
 *
 * 进度推断：基于 test_case_completed / total_test_cases（从 started 帧或 run 详情拿 total）。
 * 收到 completed / error 帧自动停止订阅。
 */
export type EvalProgressStatus =
  | 'idle'
  | 'connecting'
  | 'open'
  | 'closed'
  | 'error';

export interface UseEvalProgressOptions {
  /** 是否启用（false 不建连），默认 true */
  enabled?: boolean;
  /** 总 test_case 数（用于进度百分比；不传则按已收到 test_case_completed 推断） */
  totalTestCases?: number;
}

export interface UseEvalProgressReturn {
  /** 累积收到的事件（event + 解析后的 data 对象） */
  events: API.EvalProgressEvent[];
  /** 连接状态 */
  status: EvalProgressStatus;
  /** 推断的进度百分比 0-100 */
  progress: number;
  /** 已完成的 test_case 数 */
  completedCases: number;
  /** 主动关闭 */
  close: () => void;
  /** 最后一帧携带的摘要（completed 帧的 pass_rate/total_tokens 等） */
  summary: Record<string, unknown> | null;
}

export function useEvalProgress(
  url: string | null,
  options: UseEvalProgressOptions = {},
): UseEvalProgressReturn {
  const { enabled = true, totalTestCases } = options;
  const [events, setEvents] = useState<API.EvalProgressEvent[]>([]);
  const [status, setStatus] = useState<EvalProgressStatus>('idle');
  const [completedCases, setCompletedCases] = useState(0);
  const [summary, setSummary] = useState<Record<string, unknown> | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const closedRef = useRef(false);

  const close = useCallback(() => {
    closedRef.current = true;
    abortRef.current?.abort();
    abortRef.current = null;
    setStatus('closed');
  }, []);

  useEffect(() => {
    if (!enabled || !url) {
      setStatus('idle');
      return;
    }
    closedRef.current = false;
    setStatus('connecting');

    const ac = new AbortController();
    abortRef.current = ac;
    const headers: Record<string, string> = { Accept: 'text/event-stream' };
    const token = getJWT();
    if (token) headers.Authorization = `Bearer ${token}`;

    function handleFrame(frame: SSEFrame) {
      let data: Record<string, unknown> = {};
      try {
        data = JSON.parse(frame.data) as Record<string, unknown>;
      } catch {
        data = { raw: frame.data };
      }
      const ev: API.EvalProgressEvent = { event: frame.event as API.EvalProgressEvent['event'], data };
      setEvents((prev) => [...prev, ev]);

      if (frame.event === 'test_case_completed') {
        setCompletedCases((c) => c + 1);
      }
      if (frame.event === 'completed' || frame.event === 'error') {
        setSummary(data);
        closedRef.current = true;
        abortRef.current?.abort();
        setStatus('closed');
      }
    }

    (async () => {
      let res: Response;
      try {
        res = await fetch(url, { headers, signal: ac.signal });
      } catch (e) {
        if (ac.signal.aborted) return;
        setStatus('error');
        return;
      }
      if (!res.ok || !res.body) {
        setStatus('error');
        return;
      }
      setStatus('open');

      const reader = res.body.getReader();
      const decoder = new TextDecoder('utf-8');
      let buffer = '';

      try {
        while (true) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const { frames, rest } = parseSSEBuffer(buffer);
          buffer = rest;
          for (const frame of frames) {
            handleFrame(frame);
          }
        }
      } catch (e) {
        if (!ac.signal.aborted && !closedRef.current) {
          setStatus('error');
        }
      } finally {
        if (!closedRef.current) setStatus('closed');
      }
    })();

    return () => {
      closedRef.current = true;
      abortRef.current?.abort();
      abortRef.current = null;
    };
  }, [url, enabled]);

  const total = totalTestCases ?? 0;
  const progress =
    total > 0 ? Math.min(100, Math.round((completedCases / total) * 100)) : 0;

  return { events, status, progress, completedCases, close, summary };
}

export default useEvalProgress;
