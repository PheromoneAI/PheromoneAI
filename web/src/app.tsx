import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { RequestConfig, RunTimeLayoutConfig } from '@umijs/max';
import { history } from '@umijs/max';
import type { AxiosRequestConfig, AxiosResponse } from 'axios';
import { Avatar, Dropdown, message } from 'antd';
import { UserOutlined, SettingOutlined, LogoutOutlined } from '@ant-design/icons';
import React from 'react';
import defaultSettings from '../config/defaultSettings';
import { errorConfig } from './services/request';
import { getJWT, setJWT } from './utils/jwt';
import { t } from './locales/zh-CN';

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
 * ProLayout 配置：侧边菜单 + 面包屑 + 用户头像下拉。
 *
 * @doc https://procomponents.ant.design/components/layout
 */
export const layout: RunTimeLayoutConfig = ({ initialState }) => {
  const { currentUser } = initialState ?? {};
  return {
    ...defaultSettings,
    title: 'agentmesh',
    logo: '/logo.svg',
    menu: { locale: false },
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
    menuFooterRender: undefined,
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
 * 根布局：注入 QueryClientProvider。
 *
 * @doc https://umijs.org/docs/max/root
 */
export function rootContainer(container: React.ReactNode): React.ReactNode {
  return React.createElement(
    QueryClientProvider,
    { client: queryClient },
    container,
  );
}
