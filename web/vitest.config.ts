import { defineConfig } from 'vitest/config';
import path from 'node:path';

export default defineConfig({
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src'),
    },
    // 优先 module 字段（ESM）：@ant-design/pro-components 的 lib/ 是 CJS 但包
    // "type":"module"，走 main 会报 require/exports not defined；es/ 是 ESM。
    mainFields: ['module', 'main'],
    conditions: ['import', 'module', 'default'],
  },
  // @umijs/max 是框架包，在 vitest 下加载会触发 esbuild 的 TextEncoder 不变量问题。
  // 测试不依赖真实框架运行时（history / request 插件），整体 mock 掉。
  define: {
    'process.env.NODE_ENV': '"test"',
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./vitest.setup.ts'],
    include: ['src/**/*.{test,spec}.{ts,tsx}'],
    server: {
      deps: {
        // inline @umijs/max 以便 vi.mock 生效（默认 external 会导致 mock 失效）。
        // inline @ant-design/pro-components：它是 "type":"module" 包但 lib/index.js
        // 是 CJS，默认 external 会报 "exports is not defined in ES module scope"。
        inline: [/@umijs\/max/, /@umijs\/plugins/, /@ant-design\/pro-components/],
      },
    },
    coverage: {
      provider: 'v8',
      reporter: ['text', 'json-summary'],
    },
  },
});
