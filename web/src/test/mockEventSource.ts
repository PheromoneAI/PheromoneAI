/**
 * EventSource 测试替身（vitest 用）。
 *
 * useSSE 依赖浏览器原生 EventSource，测试时用此 mock 替换 globalThis.EventSource。
 * 提供测试辅助方法 emitOpen / emitMessage / emitError 模拟服务端行为。
 */
export class MockEventSource {
  static instances: MockEventSource[] = [];
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSED = 2;

  url: string;
  readyState: number = 0;
  onopen: ((ev: Event) => void) | null = null;
  onmessage: ((ev: MessageEvent) => void) | null = null;
  onerror: ((ev: Event) => void) | null = null;
  private listeners: Record<string, Array<(ev: MessageEvent) => void>> = {};

  constructor(url: string) {
    this.url = url;
    this.readyState = 0;
    MockEventSource.instances.push(this);
  }

  addEventListener(type: string, listener: (ev: MessageEvent) => void): void {
    (this.listeners[type] ??= []).push(listener);
  }

  removeEventListener(type: string, listener: (ev: MessageEvent) => void): void {
    this.listeners[type] = (this.listeners[type] ?? []).filter((l) => l !== listener);
  }

  dispatchEvent(): boolean {
    return true;
  }

  /** 测试辅助：模拟服务端推送一条具名事件（event: type\ndata: ...） */
  emitNamed(type: string, data: string, id?: string): void {
    const ev = new MessageEvent(type, { data, lastEventId: id });
    const arr = this.listeners[type];
    if (arr) {
      for (const l of arr) l(ev);
    }
  }

  close(): void {
    this.readyState = MockEventSource.CLOSED;
  }

  /** 测试辅助：模拟连接建立 */
  emitOpen(): void {
    this.readyState = MockEventSource.OPEN;
    this.onopen?.(new Event('open'));
  }

  /** 测试辅助：模拟服务端推送一条 message */
  emitMessage(data: string, id?: string): void {
    const ev = new MessageEvent('message', { data, lastEventId: id });
    this.onmessage?.(ev);
  }

  /**
   * 测试辅助：模拟连接错误。
   * 真实 EventSource 在可恢复错误时 readyState 保持 CONNECTING(0)，
   * 仅在不可恢复（如服务端返回 200 但后续 close）时才置 CLOSED(2)。
   * 默认模拟可恢复错误，使 useSSE 进入 'error' 态。
   */
  emitError(closed = false): void {
    this.readyState = closed ? MockEventSource.CLOSED : MockEventSource.CONNECTING;
    this.onerror?.(new Event('error'));
  }

  /** 重置所有实例记录（每个测试 beforeEach 调用） */
  static reset(): void {
    MockEventSource.instances = [];
  }
}
