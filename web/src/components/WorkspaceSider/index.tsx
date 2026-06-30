import { Avatar, Dropdown, Menu, Skeleton, Typography } from 'antd';
import {
  AppstoreOutlined,
  CloudOutlined,
  DashboardOutlined,
  RobotOutlined,
  SettingOutlined,
  TeamOutlined,
  SwapOutlined,
} from '@ant-design/icons';
import { history, useLocation } from '@umijs/max';
import type { MenuProps } from 'antd';
import { useMemo } from 'react';
import { useTeamDetail, useTeamList } from '@/services/api/team';
import { t } from '@/locales/zh-CN';

/**
 * 工作空间侧栏（/teams/:tid/* 下由 app.tsx 的 menuRender 注入）。
 *
 * 顶部：工作空间切换器（当前 Team 名 + 切换下拉，切换跳 /teams/:tid/overview）。
 * 下方：6 项 Team 内导航（概览/Agents/模型/成员/用量/设置），按权限显隐：
 * - 概览/Agents/用量：全员可见
 * - 模型/成员：owner/admin 可见
 * - 设置：仅 owner 可见
 *
 * 不依赖 ProLayout 菜单系统，完全自定义渲染（spec: 工作空间侧栏）。
 */

interface NavItem {
  key: string;
  label: string;
  icon: React.ReactNode;
  path: (tid: string) => string;
  /** 返回 true 时该项可见 */
  visible: (role: API.TeamRole) => boolean;
  /** 用于高亮当前项的路径前缀匹配段 */
  match: (pathname: string, tid: string) => boolean;
}

const NAV_ITEMS: NavItem[] = [
  {
    key: 'overview',
    label: t.team.navOverview,
    icon: <DashboardOutlined />,
    path: (tid) => `/teams/${tid}/overview`,
    visible: () => true,
    match: (p, tid) => p === `/teams/${tid}/overview`,
  },
  {
    key: 'agents',
    label: t.team.navAgents,
    icon: <RobotOutlined />,
    path: (tid) => `/teams/${tid}/agents`,
    visible: () => true,
    match: (p, tid) => p.startsWith(`/teams/${tid}/agents`),
  },
  {
    key: 'models',
    label: t.team.navModels,
    icon: <CloudOutlined />,
    path: (tid) => `/teams/${tid}/models`,
    visible: (role) => role === 'owner' || role === 'admin',
    match: (p, tid) => p.startsWith(`/teams/${tid}/models`),
  },
  {
    key: 'members',
    label: t.team.navMembers,
    icon: <TeamOutlined />,
    path: (tid) => `/teams/${tid}/members`,
    visible: (role) => role === 'owner' || role === 'admin',
    match: (p, tid) => p.startsWith(`/teams/${tid}/members`),
  },
  {
    key: 'usage',
    label: t.team.navUsage,
    icon: <AppstoreOutlined />,
    path: (tid) => `/teams/${tid}/usage`,
    visible: () => true,
    match: (p, tid) => p.startsWith(`/teams/${tid}/usage`),
  },
  {
    key: 'settings',
    label: t.team.navSettings,
    icon: <SettingOutlined />,
    path: (tid) => `/teams/${tid}/settings`,
    visible: (role) => role === 'owner',
    match: (p, tid) => p.startsWith(`/teams/${tid}/settings`),
  },
];

export default function WorkspaceSider({ tid }: { tid: string }) {
  const location = useLocation();
  const { data: team, isLoading } = useTeamDetail(tid);
  const { data: teams } = useTeamList();

  const role: API.TeamRole = team?.role ?? 'member';

  const switchMenuItems: MenuProps['items'] = useMemo(
    () =>
      (teams ?? []).map((tm) => ({
        key: tm.team_id,
        label: (
          <span>
            {tm.name}
            {tm.team_id === tid ? `（${t.team.role}：${tm.role}）` : ''}
          </span>
        ),
        onClick: () => history.push(`/teams/${tm.team_id}/overview`),
      })),
    [teams, tid],
  );

  return (
    <div
      style={{
        height: '100%',
        display: 'flex',
        flexDirection: 'column',
        padding: '12px 8px',
        background: '#FFFFFF',
      }}
    >
      {/* 工作空间切换器 */}
      {isLoading || !team ? (
        <Skeleton active paragraph={{ rows: 1 }} title={{ width: '60%' }} />
      ) : (
        <Dropdown
          menu={{ items: switchMenuItems }}
          trigger={['click']}
          placement="bottomLeft"
        >
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 10,
              padding: '8px 12px',
              borderRadius: 6,
              cursor: 'pointer',
              border: '1px solid #EBEEF5',
              marginBottom: 12,
            }}
          >
            <Avatar
              src={team.avatar || undefined}
              size="small"
              style={{ backgroundColor: '#1677FF', flexShrink: 0 }}
            >
              {team.name?.[0]?.toUpperCase()}
            </Avatar>
            <div style={{ flex: 1, minWidth: 0 }}>
              <Typography.Text
                strong
                ellipsis
                style={{ display: 'block', fontSize: 14 }}
              >
                {team.name}
              </Typography.Text>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {t.team.role}：{role}
              </Typography.Text>
            </div>
            <SwapOutlined style={{ color: '#909399' }} />
          </div>
        </Dropdown>
      )}

      {/* 6 项导航 */}
      <Menu
        mode="inline"
        selectedKeys={NAV_ITEMS.filter((it) =>
          it.match(location.pathname, tid),
        ).map((it) => it.key)}
        style={{ border: 'none', flex: 1 }}
        items={NAV_ITEMS.filter((it) => it.visible(role)).map((it) => ({
          key: it.key,
          icon: it.icon,
          label: it.label,
          onClick: () => history.push(it.path(tid)),
        }))}
      />
    </div>
  );
}
