import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { RequestConfig, RunTimeLayoutConfig } from '@umijs/max';
import { history } from '@umijs/max';
import type { AxiosRequestConfig, AxiosResponse } from 'axios';
import { App, Avatar, Button, Dropdown, message, Result, Menu } from 'antd';
import {
  UserOutlined,
  SettingOutlined,
  LogoutOutlined,
  SafetyCertificateOutlined,
  TeamOutlined,
  ThunderboltOutlined,
  CloudServerOutlined,
} from '@ant-design/icons';
import React from 'react';
import defaultSettings from '../config/defaultSettings';
import { errorConfig } from './services/request';
import { getJWT, setJWT } from './utils/jwt';
import { t } from './locales/zh-CN';
import WorkspaceSider from './components/WorkspaceSider';

/** 跳登录页并带 redirect */
function redirectToLogin(): void {
  if (location.pathname === '/login') return;
  const redirect = encodeURIComponent(location.pathname + location.search);
  history.push(`/login?redirect=${redirect}`);
}

/**
 * 全局初始化：启动时调 GET /api/auth/me，未登录跳 /login。
 *
 * @doc https://umijs.org/docs/max/initial-state
 */
export async function getInitialState(): Promise<{
  currentUser?: API.CurrentUser;
  fetchUserInfo?: () => Promise<API.CurrentUser | undefined>;
}> {
  const fetchUserInfo = async (): Promise<API.CurrentUser | undefined> => {
    try {
      const res = await fetch('/api/auth/me', {
        headers: getJWT() ? { Authorization: `Bearer ${getJWT()}` } : undefined,
      });
      if (!res.ok) return undefined;
      return (await res.json()) as API.CurrentUser;
    } catch {
      return undefined;
    }
  };

  // 登录页不拉用户信息
  if (location.pathname === '/login') {
    return { fetchUserInfo };
  }

  const currentUser = await fetchUserInfo();
  if (!currentUser) {
    redirectToLogin();
  }
  return { currentUser, fetchUserInfo };
}

/**
 * ProLayout 配置：顶栏菜单 + 工作空间侧栏 + 用户头像下拉。
 *
 * - mix 模式：顶栏显示 routes.ts 驱动的一级 3 项（团队 / Skill Hub / MCP Hub）
 * - menuRender：/teams/:tid/* 下注入自定义「工作空间侧栏」（团队切换器 + 6 项导航），
 *   其他路径隐藏 sider（顶栏足够）
 * - rightContentRender：头像左侧注入 admin 入口（仅 is_platform_admin 可见）
 * - avatarProps：头像下拉（账号设置 + 退出登录）
 *
 * @doc https://procomponents.ant.design/components/layout
 */
export const layout: RunTimeLayoutConfig = ({ initialState }) => {
  const { currentUser } = initialState ?? {};

  /** 从 location.pathname 解析当前 tid（/teams/:tid/*） */
  const matchTid = (pathname: string): string | null => {
    const m = pathname.match(/^\/teams\/([^/]+)(?:\/|$)/);
    return m ? (m[1] ?? null) : null;
  };

  // 顶部导航菜单项
  const topNavItems = [
    { key: '/teams', label: t.common.teams, icon: <TeamOutlined /> },
    { key: '/skills', label: 'Skill Hub', icon: <ThunderboltOutlined /> },
    { key: '/mcp-servers', label: 'MCP Hub', icon: <CloudServerOutlined /> },
  ];

  return {
    ...defaultSettings,
    title: 'PheromoneAI',
    logo: '/logo.svg',
    menu: { locale: false },
    // 手动渲染顶部导航（始终显示 3 项）
    headerContentRender: () => {
      return (
        <Menu
          mode="horizontal"
          selectedKeys={[location.pathname]}
          items={topNavItems}
          onClick={({ key }) => history.push(key)}
          style={{ flex: 1, minWidth: 0, border: 'none' }}
        />
      );
    },
    avatarProps: {
      src: currentUser?.avatar_url,
      title: currentUser?.display_name,
      size: 'small',
      // 头像下拉：设置 / 退出登录
      render: (_props, defaultDom) => (
        <Dropdown
          menu={{
            items: [
              {
                key: 'settings',
                icon: <SettingOutlined />,
                label: t.common.settings,
                onClick: () => history.push('/settings'),
              },
              { type: 'divider' },
              {
                key: 'logout',
                icon: <LogoutOutlined />,
                label: t.common.logout,
                onClick: () => {
                  setJWT(null);
                  history.push('/login');
                },
              },
            ],
          }}
          placement="bottomRight"
        >
          {defaultDom ?? (
            <Avatar size="small" icon={<UserOutlined />} src={currentUser?.avatar_url} />
          )}
        </Dropdown>
      ),
    },
    // 头像左侧注入 admin 入口（仅 is_platform_admin 可见）
    rightContentRender: (_headerProps, defaultDom) => {
      if (!currentUser?.is_platform_admin) return defaultDom;
      return (
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <Button
            size="small"
            icon={<SafetyCertificateOutlined />}
            onClick={() => history.push('/admin')}
          >
            管理员
          </Button>
          {defaultDom}
        </div>
      );
    },
    // 工作空间侧栏：仅 /teams/:tid/* 下渲染
    menuRender: () => {
      const tid = matchTid(location.pathname);
      if (!tid) return false; // 非团队页隐藏侧栏
      return <WorkspaceSider tid={tid} />; // 团队页显示自定义侧栏
    },
    menuFooterRender: undefined,
    // access 失败（如非 admin 访问 /admin/*）渲染 403 + 返回首页按钮（spec: 平台 Admin 路由）
    unAccessible: (
      <Result
        status="403"
        title="403"
        subTitle="抱歉，你没有权限访问该页面。"
        extra={
          <Button type="primary" onClick={() => history.push('/')}>
            返回首页
          </Button>
        }
      />
    ),
    onPageChange: () => {
      if (!currentUser && location.pathname !== '/login') {
        redirectToLogin();
      }
    },
    childrenRender: (children) => children,
  };
};

/**
 * 全局请求拦截器（Umi request 插件，基于 axios）。
 *
 * - 请求时自动注入 Authorization: Bearer <jwt>
 * - 响应 401 → 清 JWT + 跳 /login
 * - 响应 4xx/5xx → message.error 提示 message 字段（errorConfig.errorHandler）
 *
 * @doc https://umijs.org/docs/max/request
 */
export const request: RequestConfig = {
  ...errorConfig,
  requestInterceptors: [
    (config: AxiosRequestConfig) => {
      const token = getJWT();
      if (token) {
        config.headers = {
          ...config.headers,
          Authorization: `Bearer ${token}`,
        };
      }
      return config;
    },
  ],
  responseInterceptors: [
    (response: AxiosResponse) => {
      if (response.status === 401) {
        setJWT(null);
        redirectToLogin();
      }
      return response;
    },
  ],
};

// TanStack Query 全局配置
// spec: staleTime 30s / retry 1 / refetchOnWindowFocus false / mutations retry 0
// 不 export：queryClient 不在 Umi validKeys 白名单，仅 rootContainer 内部使用。
const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      retry: 1,
      refetchOnWindowFocus: false,
    },
    mutations: {
      retry: 0,
      onError: (error) => {
        message.error(error instanceof Error ? error.message : '操作失败');
      },
    },
  },
});

/**
 * 根布局：注入 QueryClientProvider + App.Provider（用于 message API）。
 *
 * @doc https://umijs.org/docs/max/root
 */
export function rootContainer(container: React.ReactNode): React.ReactNode {
  return React.createElement(
    App,
    null,
    React.createElement(QueryClientProvider, { client: queryClient }, container),
  );
}
