import { useCallback, useEffect, useRef, useState } from 'react';
import { getJWT } from '@/app';

export type SSEStatus = 'idle' | 'connecting' | 'open' | 'closed' | 'error';

export interface UseSSEOptions<T> {
  /** 收到一条事件时回调（按 event 类型解析后的 data） */
  onEvent?: (event: T) => void;
  /** 连接出错回调 */
  onError?: (event: Event) => void;
  /** 是否启用（false 时不建连），默认 true */
  enabled?: boolean;
}

export interface UseSSEReturn<T> {
  /** 累积收到的事件列表（unmount 时清空） */
  events: T[];
  /** 当前连接状态 */
  status: SSEStatus;
  /** 主动关闭连接 */
  close: () => void;
}

/** 把 JWT 作为 token query 参数拼到 URL 上 */
function appendToken(url: string, token: string | null): string {
  if (!token) return url;
  const sep = url.includes('?') ? '&' : '?';
  return `${url}${sep}token=${encodeURIComponent(token)}`;
}

/** 安全 JSON 解析；解析失败返回 undefined（透传原始字符串当 T 是 string 时由调用方处理） */
function safeParse<T>(data: string): T | undefined {
  try {
    return JSON.parse(data) as T;
  } catch {
    // 非 JSON（如纯文本心跳），原样返回
    return data as unknown as T;
  }
}

/**
 * 统一 SSE 消费 Hook。
 *
 * 设计要点（见 openspec/changes/bootstrap-web-skeleton/specs/web-skeleton/spec.md）：
 * - 封装 EventSource 生命周期：connecting → open → closed/error
 * - Last-Event-ID 自动重连：浏览器原生 EventSource 在网络断开后会自动重连，
 *   并携带上次最后一条事件的 `id`（由后端在 SSE 响应里写入 `id:` 行）。
 *   这里不手动管理 Last-Event-ID，交给浏览器原生能力 + 后端 `id:` 字段。
 * - JWT 通过 query string 传递：EventSource 不支持自定义 Header，
 *   后端 SSE 端点允许 `?token=<jwt>` 方式鉴权（见 design.md）。
 * - unmount cleanup：组件卸载自动 close，避免内存泄漏。
 *
 * @param url SSE 端点 URL（null 时不建连）
 * @param options onEvent / onError / enabled
 */
export function useSSE<T = unknown>(
  url: string | null,
  options: UseSSEOptions<T> = {},
): UseSSEReturn<T> {
  const { onEvent, onError, enabled = true } = options;
  const [events, setEvents] = useState<T[]>([]);
  const [status, setStatus] = useState<SSEStatus>('idle');
  const esRef = useRef<EventSource | null>(null);

  // 用 ref 持有最新回调，避免 effect 频繁重建连接
  const onEventRef = useRef(onEvent);
  const onErrorRef = useRef(onError);
  useEffect(() => {
    onEventRef.current = onEvent;
    onErrorRef.current = onError;
  });

  const close = useCallback(() => {
    if (esRef.current) {
      esRef.current.close();
      esRef.current = null;
      setStatus('closed');
    }
  }, []);

  useEffect(() => {
    if (!enabled || !url) {
      setStatus('idle');
      return;
    }

    // JWT 走 query string（EventSource 不支持自定义 Header）
    const finalUrl = appendToken(url, getJWT());
    setStatus('connecting');

    const es = new EventSource(finalUrl);
    esRef.current = es;

    es.onopen = () => setStatus('open');
    es.onerror = (e) => {
      setStatus('error');
      onErrorRef.current?.(e);
      // 浏览器原生 EventSource 会自动重连，这里不手动 close
      // （close 后原生重连也会停止）。仅在 readyState=CLOSED 时标记 closed。
      if (es.readyState === EventSource.CLOSED) {
        setStatus('closed');
      }
    };

    // 监听具名事件 + 默认 message 事件
    es.onmessage = (e) => {
      const parsed = safeParse<T>(e.data);
      if (parsed !== undefined) {
        setEvents((prev) => [...prev, parsed]);
        onEventRef.current?.(parsed);
      }
    };

    return () => {
      // unmount cleanup
      es.close();
      if (esRef.current === es) {
        esRef.current = null;
      }
      setStatus('closed');
    };
  }, [url, enabled]);

  return { events, status, close };
}

export default useSSE;
