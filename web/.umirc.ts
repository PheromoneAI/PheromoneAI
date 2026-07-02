import { defineConfig } from '@umijs/max';
import defaultSettings from './config/defaultSettings';
import proxy from './config/proxy';
import routes from './config/routes';
import { antdTheme } from './config/theme';

export default defineConfig({
  /**
   * @doc https://umijs.org/docs/api/config
   * PheromoneAI 管理后台总配置。所有插件开关、路由、代理、主题集中在此。
   */
  hash: true,
  antd: {
    // antd 全局主题 token（colorPrimary / borderRadius / fontFamily / 组件 token）
    // 经 ConfigProvider 注入；ProLayout 专属 token 在 defaultSettings.token
    theme: antdTheme,
  },
  request: {},
  access: {},
  model: {},
  initialState: {},
  layout: {
    locale: false,
    ...defaultSettings,
  },
  routes,
  proxy: proxy['dev'],
  npmClient: 'pnpm',
  mock: {
    // 禁用 mock：本地开发直连真实后端（admin:8080，见 proxy）。
    // mock 文件保留供无后端时预览，需要时删掉此 exclude 或设 MOCK=1 单独跑。
    exclude: ['mock/**/*'],
  },
  jsMinifier: 'esbuild',
  // esbuild 分包压缩时 helper 函数名可能跨 chunk 冲突，开 IIFE 隔离
  esbuildMinifyIIFE: true,
  targets: { chrome: 120 },
  // spec: build 产物启用 sourcemap（umi 用 devtool 控制，非 sourcemap 键）
  devtool: 'source-map',
  svgr: {},
  exportStatic: {},
});
