import { Avatar, Card, Dropdown, Tag, Tooltip } from 'antd';
import {
  SettingOutlined,
  TeamOutlined,
  CloudServerOutlined,
  MoreOutlined,
} from '@ant-design/icons';
import { history } from '@umijs/max';
import type { MenuProps } from 'antd';
import type { FC } from 'react';
import {
  TEAM_ROLE_COLOR,
  TEAM_ROLE_LABEL,
  DESC_TRUNCATE,
} from './constants';
import { t } from '@/locales/zh-CN';

interface TeamCardProps {
  team: API.Team;
}

/** 截断 description 到 max 字符（按码点） */
function truncate(s: string, max: number): string {
  const runes = Array.from(s);
  return runes.length > max ? `${runes.slice(0, max).join('')}…` : s;
}

/**
 * Team 卡片（ProList renderItem 用）。
 *
 * 布局：Avatar + 名称 + 角色 Tag + description（max 60 截断）+ 底部统计。
 * 点击卡片正文跳 /teams/{team_id}；右上角操作下拉 owner/admin 可见
 * （成员管理 / 模型管理 / 设置）。
 */
const TeamCard: FC<TeamCardProps> = ({ team }) => {
  const canManage = team.role === 'owner' || team.role === 'admin';

  const menuItems: MenuProps['items'] = canManage
    ? [
        {
          key: 'members',
          icon: <TeamOutlined />,
          label: t.team.members,
          onClick: () => history.push(`/teams/${team.team_id}/members`),
        },
        {
          key: 'models',
          icon: <CloudServerOutlined />,
          label: t.team.models,
          onClick: () => history.push(`/teams/${team.team_id}/models`),
        },
        {
          key: 'settings',
          icon: <SettingOutlined />,
          label: t.team.settings,
          onClick: () => history.push(`/teams/${team.team_id}`),
        },
      ]
    : [];

  return (
    <Card
      hoverable
      styles={{ body: { padding: 16 } }}
      onClick={() => history.push(`/teams/${team.team_id}`)}
    >
      <div style={{ display: 'flex', alignItems: 'flex-start', gap: 12 }}>
        <Avatar src={team.avatar || undefined} size={40}>
          {team.name?.[0]?.toUpperCase()}
        </Avatar>
        <div style={{ flex: 1, minWidth: 0 }}>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              minWidth: 0,
            }}
          >
            <span
              className="text-ellipsis"
              style={{ fontWeight: 600, fontSize: 15 }}
            >
              {team.name}
            </span>
            <Tag color={TEAM_ROLE_COLOR[team.role]}>
              {TEAM_ROLE_LABEL[team.role]}
            </Tag>
          </div>
          {team.description ? (
            <Tooltip title={team.description}>
              <div
                className="text-ellipsis"
                style={{ color: '#909399', fontSize: 13, marginTop: 2 }}
              >
                {truncate(team.description, DESC_TRUNCATE)}
              </div>
            </Tooltip>
          ) : null}
          <div style={{ color: '#909399', fontSize: 13, marginTop: 8 }}>
            {team.member_count} {t.team.memberUnit} · {team.agent_count}{' '}
            {t.team.agentUnit}
          </div>
        </div>
        {canManage ? (
          <Dropdown
            menu={{ items: menuItems }}
            trigger={['click']}
            placement="bottomRight"
          >
            <MoreOutlined
              onClick={(e) => e.stopPropagation()}
              style={{ fontSize: 18, color: '#909399' }}
            />
          </Dropdown>
        ) : null}
      </div>
    </Card>
  );
};

export default TeamCard;
