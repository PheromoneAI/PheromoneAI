import { describe, it, expect } from 'vitest';
import { parseSSEBuffer, parseFrame } from './parseEvalSSE';

describe('parseEvalSSE', () => {
  describe('parseFrame', () => {
    it('解析标准 event+data 帧', () => {
      const frame = parseFrame('event: completed\ndata: {"pass_rate":0.9}');
      expect(frame).toEqual({
        event: 'completed',
        data: '{"pass_rate":0.9}',
      });
    });

    it('多行 data 按 \\n 拼接（SSE 规范）', () => {
      const frame = parseFrame('event: step_completed\ndata: line1\ndata: line2');
      expect(frame?.event).toBe('step_completed');
      expect(frame?.data).toBe('line1\nline2');
    });

    it('无 event 字段时默认 message', () => {
      const frame = parseFrame('data: hello');
      expect(frame?.event).toBe('message');
      expect(frame?.data).toBe('hello');
    });

    it('注释行（心跳）忽略', () => {
      const frame = parseFrame(': heartbeat\ndata: hello');
      expect(frame?.data).toBe('hello');
    });

    it('无 data 行返回 null', () => {
      expect(parseFrame('event: noop')).toBeNull();
      expect(parseFrame(': only comment')).toBeNull();
      expect(parseFrame('')).toBeNull();
    });

    it('data 值首个前导空格被去掉（SSE 规范只去一个）', () => {
      // SSE 规范：data 字段值若以一个空格开头则去掉该空格；多空格保留其余。
      expect(parseFrame('data: spaced')?.data).toBe('spaced');
      expect(parseFrame('data:  two')?.data).toBe(' two');
    });
  });

  describe('parseSSEBuffer', () => {
    it('单帧解析后 rest 为空', () => {
      const { frames, rest } = parseSSEBuffer(
        'event: started\ndata: {}\n\n',
      );
      expect(frames).toHaveLength(1);
      expect(frames[0]?.event).toBe('started');
      expect(rest).toBe('');
    });

    it('多帧一次性解析', () => {
      const buf = [
        'event: started\ndata: {}\n\n',
        'event: test_case_completed\ndata: {"index":0}\n\n',
        'event: completed\ndata: {"pass_rate":1.0}\n\n',
      ].join('');
      const { frames, rest } = parseSSEBuffer(buf);
      expect(frames).toHaveLength(3);
      expect(frames[0]?.event).toBe('started');
      expect(frames[1]?.event).toBe('test_case_completed');
      expect(frames[2]?.event).toBe('completed');
      expect(rest).toBe('');
    });

    it('半帧保留在 rest（下次拼接）', () => {
      const buf = 'event: started\ndata: {}\n\nevent: incomplete';
      const { frames, rest } = parseSSEBuffer(buf);
      expect(frames).toHaveLength(1);
      expect(rest).toBe('event: incomplete');
    });

    it('心跳帧被忽略（注释行无 data）', () => {
      const { frames } = parseSSEBuffer(': heartbeat\n\n');
      expect(frames).toHaveLength(0);
    });

    it('跨 chunk 拼接：先半帧再补全', () => {
      const part1 = parseSSEBuffer('event: step_compl');
      expect(part1.frames).toHaveLength(0);
      expect(part1.rest).toBe('event: step_compl');
      const part2 = parseSSEBuffer(
        part1.rest + 'eted\ndata: {"ok":true}\n\n',
      );
      expect(part2.frames).toHaveLength(1);
      expect(part2.frames[0]?.event).toBe('step_completed');
      expect(part2.rest).toBe('');
    });

    it('兼容 \\r\\n\\r\\n 分隔', () => {
      const { frames } = parseSSEBuffer(
        'event: started\ndata: {}\r\n\r\n',
      );
      expect(frames).toHaveLength(1);
      expect(frames[0]?.event).toBe('started');
    });
  });
});
