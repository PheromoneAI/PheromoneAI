import type { ThemeConfig } from 'antd';

/**
 * 主题 token 覆盖（参考 openspec/changes/bootstrap-web-skeleton/design.md 配色规范）。
 *
 * 避坑清单（少 AI 味）：
 * - 不用紫色 / 渐变背景
 * - borderRadius=6（不用 12+）
 * - 优先系统中文字体（PingFang SC / Microsoft YaHei）
 *
 * 拆为两部分：
 * - antdTheme: antd ConfigProvider 的 ThemeConfig（colorPrimary / borderRadius / fontFamily / 组件 token）
 * - proLayoutToken: ProLayout 专属 token（bgLayout / sider / header 背景）
 */

/** antd 全局主题 token（注入 ConfigProvider） */
export const antdTheme: ThemeConfig = {
  token: {
    colorPrimary: '#1677FF',
    colorSuccess: '#22C55E',
    colorWarning: '#F59E0B',
    colorError: '#EF4444',
    colorInfo: '#909399',
    colorBgLayout: '#F5F7FA',
    colorBorder: '#EBEEF5',
    borderRadius: 6,
    fontFamily:
      '-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", "Helvetica Neue", Helvetica, Arial, sans-serif',
  },
  components: {
    Layout: {
      // 顶栏 / 侧栏用纯色，禁止渐变（spec: SHALL NOT 在 ProLayout 顶栏/侧栏使用渐变背景）
      headerBg: '#FFFFFF',
      siderBg: '#FFFFFF',
      bodyBg: '#F5F7FA',
    },
    Card: {
      colorBgContainer: '#FFFFFF',
      colorBorderSecondary: '#EBEEF5',
    },
    Table: {
      // 信息密度高：middle 行高紧凑
      cellPaddingBlock: 12,
    },
  },
};

/** ProLayout 专属 token（layout 背景等，结构与 antd ThemeConfig 不同） */
export const proLayoutToken = {
  // layout 整体背景（浅灰偏冷）
  bgLayout: '#F5F7FA',
  header: {
    colorBgHeader: '#FFFFFF',
  },
  sider: {
    colorMenuBackground: '#FFFFFF',
  },
  pageContainer: {
    colorBgPageContainer: '#F5F7FA',
  },
};

export default antdTheme;
