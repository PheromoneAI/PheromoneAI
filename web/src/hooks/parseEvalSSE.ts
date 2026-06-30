/**
 * SSE 帧解析纯函数（fetch + ReadableStream 模式）。
 *
 * 后端 eval 进度 SSE（internal/eval/handler/sse.go writeSSEEvent）帧格式：
 *
 *   event: <type>\n
 *   data: <json line 1>\n
 *   data: <json line 2>\n
 *   \n
 *
 * 多行 data 按 SSE 规范用 \n 拼接。帧以空行（\n\n）分隔。
 * 注释行以 `:` 开头（心跳 `: heartbeat`）忽略。
 *
 * 独立于 React，便于单测。
 */

export interface SSEFrame {
  event: string;
  data: string;
}

/**
 * 把累积的 buffer 解析为完整帧 + 剩余未闭合片段。
 *
 * @param buffer 已收到的原始文本（可能含多个帧 + 半帧）
 * @returns { frames, rest } frames 是完整帧数组，rest 是尾部未闭合片段（下次拼接）
 */
/** 解析单帧文本为 { event, data }。注释行/空帧返回 null。 */
export function parseFrame(raw: string): SSEFrame | null {
  const lines = raw.split(/\r?\n/);
  let event = 'message';
  const dataLines: string[] = [];
  for (const line of lines) {
    if (line === '' || line.startsWith(':')) continue; // 空行/注释
    const idx = line.indexOf(':');
    const field = idx === -1 ? line : line.slice(0, idx);
    const value = idx === -1 ? '' : line.slice(idx + 1).replace(/^ /, '');
    if (field === 'event') event = value;
    else if (field === 'data') dataLines.push(value);
  }
  if (dataLines.length === 0) return null;
  return { event, data: dataLines.join('\n') };
}

export function parseSSEBuffer(buffer: string): {
  frames: SSEFrame[];
  rest: string;
} {
  const frames: SSEFrame[] = [];
  let rest = buffer;
  // 帧以 \n\n 分隔（兼容 \r\n\r\n）
  const sep = /\r?\n\r?\n/;
  while (true) {
    const m = rest.match(sep);
    if (!m || m.index === undefined) break;
    const raw = rest.slice(0, m.index);
    rest = rest.slice(m.index + m[0].length);
    const frame = parseFrame(raw);
    if (frame) frames.push(frame);
  }
  return { frames, rest };
}
