import { ProLayoutProps } from '@ant-design/pro-components';
import { proLayoutToken } from './theme';

/**
 * ProLayout 默认设置。
 *
 * 设计审美约束（见 openspec/project.md「设计审美原则」）：
 * - navTheme: 'light' —— 避免深色 AI 味，国内中后台偏好浅色
 * - layout: 'mix' —— 顶栏 + 侧栏混合
 * - colorPrimary: '#1677FF' —— AntD 默认蓝，中国互联网产品主流色
 * - borderRadius: 6 —— 不用 12+ 圆角（在 antdTheme.token，由 ConfigProvider 注入）
 *
 * 注意：antd 全局 token（colorPrimary / borderRadius / fontFamily）走 antdTheme，
 * 经 .umirc.ts 的 antd.configProvider 注入；这里只放 ProLayout 专属 token。
 */
const defaultSettings: ProLayoutProps = {
  title: 'PheromoneAI',
  logo: '/logo.svg',
  navTheme: 'light',
  layout: 'mix',
  splitMenus: false,
  // 顶部 3 项均为叶子路由无 children，sider 默认空；空时自动隐藏 sider，
  // 仅 /teams/:tid/* 下由 app.tsx 的 menuRender 注入工作空间侧栏。
  suppressSiderWhenMenuEmpty: true,
  colorPrimary: '#1677FF',
  contentWidth: 'Fluid',
  fixedHeader: true,
  fixSiderbar: true,
  siderWidth: 220,
  token: proLayoutToken,
};

export default defaultSettings;
