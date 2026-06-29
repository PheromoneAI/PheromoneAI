import '@testing-library/jest-dom/vitest';
import { vi } from 'vitest';
import { MockEventSource } from './src/test/mockEventSource';

// jsdom 自带 localStorage / location，这里仅做隔离清理与 EventSource 替换。

// jsdom 不带 matchMedia，antd 的 responsiveObserver（Card/Grid/Drawer 等）依赖它。
// 提供一个最小 polyfill（返回 no-match + 空 listeners）。
Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  }),
});

// jsdom 不带 ResizeObserver，pro-components 的 rc-resize-observer（ProTable/ProList/
// Drawer 等）依赖它。提供 noop polyfill。
class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}
Object.defineProperty(globalThis, 'ResizeObserver', {
  writable: true,
  value: ResizeObserverStub,
});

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
