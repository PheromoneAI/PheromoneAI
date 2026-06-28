import '@testing-library/jest-dom/vitest';
import { vi } from 'vitest';
import { MockEventSource } from './src/test/mockEventSource';

// jsdom 自带 localStorage / location，这里仅做隔离清理与 EventSource 替换。

// 用 MockEventSource 替换全局 EventSource（useSSE 依赖它）
Object.defineProperty(globalThis, 'EventSource', {
  value: MockEventSource,
  writable: true,
});

// message.error 等 antd 静态方法在 jsdom 下会触发 DOM 渲染，静默即可
vi.mock('antd', async () => {
  const actual = await vi.importActual<typeof import('antd')>('antd');
  return {
    ...actual,
    message: {
      ...actual.message,
      error: vi.fn(),
      success: vi.fn(),
      warning: vi.fn(),
      info: vi.fn(),
    },
  };
});

export { vi };
