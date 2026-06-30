import { useCallback, useRef, useState } from 'react';
import { getJWT } from '@/utils/jwt';
import { api } from '@/services/api/client';

/**
 * 沙盒聊天事件流 Hook（TestTab / ChatWindow 用）。
 *
 * 后端契约：POST /api/agents/:name/sandbox/runs/stream（admin JWT + RequireAgentRole write+）
 * - 请求体：{ input: [{role, content}], thread_id? }（thread_id 强制 sandbox- 前缀，未传后端生成）
 * - 响应：SSE 流，具名事件 pending → token/thinking/tool_call/tool_result → end
 *
 * 关键：沙盒端点是 POST + Authorization header，浏览器 EventSource 只能 GET 且
 * 无法注入 header，因此**不走 useSSE**，改用 fetch + ReadableStream + TextDecoder
 * 解析 SSE 帧（`event:` / `data:` / `id:` 行，空行分隔）。JWT 走 Authorization
 * header（与 api 封装一致），不进 URL query。
 *
 * 消息状态机：idle → sending(POST 发起) → receiving(SSE 流式) → completed(收到 end) → idle
 */

/** 沙盒 SSE 事件 data 形状（对齐 internal/worker/events.go eventConverter） */
export interface SandboxEvent {
  event:
    | 'pending'
    | 'token'
    | 'thinking'
    | 'tool_call'
    | 'tool_result'
    | 'interrupt'
    | 'error'
    | 'end';
  data: {
    run_id?: string;
    seq?: number;
    content?: string;
    tool?: string;
    /** tool_call / tool_result 的入参 */
    input?: unknown;
    output?: unknown;
    error?: string;
    status?: string;
    duration_ms?: number;
    input_tokens?: number;
    output_tokens?: number;
    total_tokens?: number;
  };
  id?: string;
}

export type ChatPhase = 'idle' | 'sending' | 'receiving' | 'completed' | 'error';

/** ChatWindow 渲染用的归并消息（把 token/thinking/tool_call 事件归并成一条 assistant 消息） */
export interface ChatMessage {
  role: 'user' | 'assistant' | 'system';
  content: string;
  /** assistant 消息的 thinking 片段（灰色斜体） */
  thinking?: string;
  /** 工具调用卡片（tool_call + 对应 tool_result） */
  toolCalls?: Array<{
    tool: string;
    input?: unknown;
    output?: unknown;
    status: 'loading' | 'success' | 'error';
  }>;
}

export interface UseAgentEventsReturn {
  /** 归并后的消息列表（user + assistant 交替） */
  messages: ChatMessage[];
  /** 当前 run 阶段 */
  phase: ChatPhase;
  /** 当前 run_id（pending 帧拿到后填充，cancel 用） */
  runID: string | null;
  /** 当前 thread_id（首次发送生成，重置时换新） */
  threadID: string | null;
  /** 累计 token 用量（end 帧更新） */
  totalTokens: number;
  /** 错误信息（error 事件 / fetch 失败） */
  error: string | null;
  /** 发送一条用户消息 */
  sendMessage: (text: string) => void;
  /** 取消当前运行（调 cancel 端点） */
  cancel: () => void;
  /** 重置会话（换新 thread_id，清空消息） */
  reset: () => void;
}

const SANDBOX_EVENT_TYPES = new Set<SandboxEvent['event']>([
  'pending',
  'token',
  'thinking',
  'tool_call',
  'tool_result',
  'interrupt',
  'error',
  'end',
]);

/**
 * 解析 SSE 响应流。按 SSE 规范：行缓冲，空行触发一帧派发；`event:` / `data:` /
 * `id:` 前缀；多行 data 用 \n 拼接。注释行（`:` 开头，如心跳）忽略。
 */
function parseSSEChunk(
  buffer: { text: string },
  chunk: string,
  onEvent: (ev: SandboxEvent) => void,
): void {
  buffer.text += chunk;
  const lines = buffer.text.split('\n');
  // 保留最后一段（可能是不完整行）
  buffer.text = lines.pop() ?? '';

  let event = 'message';
  const dataLines: string[] = [];
  let id: string | undefined;
  let hasFrame = false;

  const flush = () => {
    if (!hasFrame) return;
    const data = dataLines.join('\n');
    if (SANDBOX_EVENT_TYPES.has(event as SandboxEvent['event'])) {
      let parsed: unknown = data;
      try {
        parsed = JSON.parse(data);
      } catch {
        // 非 JSON（罕见），原样当 content
      }
      onEvent({ event: event as SandboxEvent['event'], data: parsed as SandboxEvent['data'], id });
    }
    event = 'message';
    dataLines.length = 0;
    id = undefined;
    hasFrame = false;
  };

  for (const line of lines) {
    if (line === '') {
      flush();
      continue;
    }
    if (line.startsWith(':')) continue; // 注释 / 心跳
    if (line.startsWith('event:')) {
      event = line.slice(6).trim();
      hasFrame = true;
    } else if (line.startsWith('data:')) {
      dataLines.push(line.slice(5).replace(/^ /, ''));
      hasFrame = true;
    } else if (line.startsWith('id:')) {
      id = line.slice(3).trim();
      hasFrame = true;
    }
  }
}

/** 生成新 thread_id（沙盒前缀 + 随机串；后端未传时也会生成，这里前端预生成便于重置） */
function newThreadID(): string {
  const rand = Math.random().toString(36).slice(2, 10);
  return `sandbox-${rand}`;
}

// --- helpers：把流式事件归并进最后一条 assistant 消息 ---------------------

function appendAssistantContent(prev: ChatMessage[], content: string): ChatMessage[] {
  if (prev.length === 0) return prev;
  const next = [...prev];
  const last = next[next.length - 1];
  if (last && last.role === 'assistant') {
    next[next.length - 1] = { ...last, content: last.content + content };
  }
  return next;
}

function appendAssistantThinking(prev: ChatMessage[], thinking: string): ChatMessage[] {
  if (prev.length === 0) return prev;
  const next = [...prev];
  const last = next[next.length - 1];
  if (last && last.role === 'assistant') {
    next[next.length - 1] = { ...last, thinking: (last.thinking ?? '') + thinking };
  }
  return next;
}

function appendToolCall(prev: ChatMessage[], tool: string, input?: unknown): ChatMessage[] {
  if (prev.length === 0) return prev;
  const next = [...prev];
  const last = next[next.length - 1];
  if (last && last.role === 'assistant') {
    const toolCalls = [...(last.toolCalls ?? []), { tool, input, status: 'loading' as const }];
    next[next.length - 1] = { ...last, toolCalls };
  }
  return next;
}

function appendToolResult(
  prev: ChatMessage[],
  tool: string,
  output?: unknown,
  err?: string,
): ChatMessage[] {
  if (prev.length === 0) return prev;
  const next = [...prev];
  const last = next[next.length - 1];
  if (last && last.role === 'assistant' && last.toolCalls) {
    // 倒序找第一个同名 loading 的 tool_call 填结果
    const toolCalls = [...last.toolCalls];
    for (let i = toolCalls.length - 1; i >= 0; i--) {
      const tc = toolCalls[i];
      if (tc && tc.tool === tool && tc.status === 'loading') {
        toolCalls[i] = {
          ...tc,
          output,
          status: err ? 'error' : 'success',
        };
        break;
      }
    }
    next[next.length - 1] = { ...last, toolCalls };
  }
  return next;
}

export function useAgentEvents(agentName: string): UseAgentEventsReturn {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [phase, setPhase] = useState<ChatPhase>('idle');
  const [runID, setRunID] = useState<string | null>(null);
  const [threadID, setThreadID] = useState<string | null>(null);
  const [totalTokens, setTotalTokens] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const threadRef = useRef<string | null>(null);
  const runIDRef = useRef<string | null>(null);

  const handleMessageEvent = useCallback((ev: SandboxEvent) => {
    switch (ev.event) {
      case 'pending':
        if (ev.data.run_id) {
          runIDRef.current = ev.data.run_id;
          setRunID(ev.data.run_id);
        }
        setPhase('receiving');
        break;
      case 'token':
        setMessages((prev) => appendAssistantContent(prev, ev.data.content ?? ''));
        break;
      case 'thinking':
        setMessages((prev) => appendAssistantThinking(prev, ev.data.content ?? ''));
        break;
      case 'tool_call':
        setMessages((prev) =>
          appendToolCall(prev, ev.data.tool ?? 'tool', ev.data.input),
        );
        break;
      case 'tool_result':
        setMessages((prev) =>
          appendToolResult(prev, ev.data.tool ?? 'tool', ev.data.output, ev.data.error),
        );
        break;
      case 'error':
        setError(ev.data.error ?? '运行出错');
        setPhase('error');
        break;
      case 'end':
        if (typeof ev.data.total_tokens === 'number') {
          setTotalTokens(ev.data.total_tokens);
        }
        setPhase('completed');
        break;
      case 'interrupt':
        setPhase('completed');
        break;
      default:
        break;
    }
  }, []);

  const sendMessage = useCallback(
    (text: string) => {
      if (!text.trim()) return;
      if (phase === 'sending' || phase === 'receiving') return;

      // 首次发送生成 thread_id，后续复用
      if (!threadRef.current) {
        threadRef.current = newThreadID();
        setThreadID(threadRef.current);
      }
      const tid = threadRef.current;

      setError(null);
      setPhase('sending');
      setMessages((prev) => [...prev, { role: 'user', content: text }, { role: 'assistant', content: '' }]);

      const controller = new AbortController();
      abortRef.current = controller;

      const url = `/api/agents/${agentName}/sandbox/runs/stream`;
      fetch(url, {
        method: 'POST',
        signal: controller.signal,
        headers: {
          'Content-Type': 'application/json',
          ...(getJWT() ? { Authorization: `Bearer ${getJWT()}` } : {}),
          'Last-Event-ID': '',
        },
        body: JSON.stringify({
          input: [{ role: 'user', content: text }],
          thread_id: tid,
        }),
      })
        .then(async (resp) => {
          if (!resp.ok) {
            const msg = await resp.text().catch(() => '');
            throw new Error(`HTTP ${resp.status}: ${msg}`);
          }
          if (!resp.body) throw new Error('no response body');
          setPhase('receiving');
          const reader = resp.body.getReader();
          const decoder = new TextDecoder('utf-8');
          const buffer = { text: '' };
          // eslint-disable-next-line no-constant-condition
          while (true) {
            const { done, value } = await reader.read();
            if (done) break;
            parseSSEChunk(buffer, decoder.decode(value, { stream: true }), handleMessageEvent);
          }
          // 流结束但没收到 end 事件，也置 completed
          setPhase((p) => (p === 'receiving' ? 'completed' : p));
        })
        .catch((err: unknown) => {
          if (err instanceof DOMException && err.name === 'AbortError') return;
          setError(err instanceof Error ? err.message : '发送失败');
          setPhase('error');
        })
        .finally(() => {
          abortRef.current = null;
        });
    },
    [agentName, phase, handleMessageEvent],
  );

  const cancel = useCallback(() => {
    if (abortRef.current) {
      abortRef.current.abort();
    }
    const rid = runIDRef.current;
    const tid = threadRef.current;
    if (rid && tid) {
      // 调内部 cancel 端点（admin JWT + RequireAgentRole，已由 api 封装注入 JWT）
      api.post(`/api/threads/${tid}/runs/${rid}/cancel`, { action: 'interrupt' }).catch(() => {
        // best-effort：UI 已 abort fetch
      });
    }
    setPhase('completed');
  }, []);

  const reset = useCallback(() => {
    if (abortRef.current) abortRef.current.abort();
    threadRef.current = null;
    runIDRef.current = null;
    setThreadID(null);
    setRunID(null);
    setMessages([]);
    setTotalTokens(0);
    setError(null);
    setPhase('idle');
  }, []);

  return {
    messages,
    phase,
    runID,
    threadID,
    totalTokens,
    error,
    sendMessage,
    cancel,
    reset,
  };
}

export default useAgentEvents;