import { defineConfig } from '@umijs/max';
import defaultSettings from './config/defaultSettings';
import proxy from './config/proxy';
import routes from './config/routes';
import { antdTheme } from './config/theme';

export default defineConfig({
  /**
   * @doc https://umijs.org/docs/api/config
   * agentmesh 管理后台总配置。所有插件开关、路由、代理、主题集中在此。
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
    // 生产构建禁用 mock：max build 默认不打 mock，这里显式声明
    exclude: process.env.NODE_ENV === 'production' ? ['mock/**/*'] : [],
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
