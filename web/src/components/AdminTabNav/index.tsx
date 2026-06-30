import { Menu } from 'antd';
import { history, useLocation } from '@umijs/max';
import {
  TeamOutlined,
  UserOutlined,
  ThunderboltOutlined,
  CloudServerOutlined,
} from '@ant-design/icons';
import { t } from '@/locales/zh-CN';

/**
 * Admin 控制台内部导航（/admin/* 下每个页顶部渲染）。
 *
 * 4 项：Team / 用户 / Skill 审核 / MCP 审核。当前页高亮。
 * /admin/* 不进 ProLayout 顶栏菜单（hideInMenu），靠此组件提供内部切换。
 */
const ITEMS = [
  { key: 'teams', label: t.admin.teams, icon: <TeamOutlined />, path: '/admin/teams' },
  { key: 'users', label: t.admin.users, icon: <UserOutlined />, path: '/admin/users' },
  { key: 'skills', label: t.admin.skills, icon: <ThunderboltOutlined />, path: '/admin/skills' },
  { key: 'mcp-servers', label: t.admin.mcps, icon: <CloudServerOutlined />, path: '/admin/mcp-servers' },
];

export default function AdminTabNav({ active }: { active: string }) {
  const location = useLocation();
  return (
    <Menu
      mode="horizontal"
      selectedKeys={[active]}
      style={{ marginBottom: 16, borderBottom: '1px solid #EBEEF5' }}
      items={ITEMS.map((it) => ({
        key: it.key,
        icon: it.icon,
        label: it.label,
        onClick: () => {
          if (location.pathname !== it.path) history.push(it.path);
        },
      }))}
    />
  );
}
