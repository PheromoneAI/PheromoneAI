import { Avatar, Card, Dropdown, Tag } from 'antd';
import {
  CopyOutlined,
  EditOutlined,
  DeleteOutlined,
  MoreOutlined,
} from '@ant-design/icons';
import type { MenuProps } from 'antd';
import type { FC } from 'react';
import { history } from '@umijs/max';
import { t } from '@/locales/zh-CN';

/** Agent 状态徽章配色（spec: draft 灰 / published 绿 / disabled 黄 / archived 紫灰） */
const STATUS_COLOR: Record<API.Agent['status'], string> = {
  draft: 'default',
  published: 'green',
  disabled: 'orange',
  archived: 'purple',
};

const STATUS_LABEL: Record<API.Agent['status'], string> = {
  draft: t.status.draft,
  published: t.status.published,
  disabled: t.status.disabled,
  archived: t.status.archived,
};

const VISIBILITY_COLOR: Record<API.Agent['visibility'], string> = {
  private: 'default',
  public: 'blue',
};

interface AgentCardProps {
  agent: API.Agent;
  /** 操作回调（v0.1 仅占位跳转；CRUD 由 add-web-agent-detail-tabs 接管） */
  onEdit?: (agent: API.Agent) => void;
  onDuplicate?: (agent: API.Agent) => void;
  onDelete?: (agent: API.Agent) => void;
  /** Team ID for route construction */
  teamId?: string;
}

/**
 * Agent 卡片（TeamDetail 的 Agent Tab 用）。
 *
 * 状态徽章 + 可见性 Tag + name + description + 今日调用占位 + 操作菜单。
 * Agent 详情页由 add-web-agent-detail-tabs 接管，点击卡片跳详情。
 */
const AgentCard: FC<AgentCardProps> = ({ agent, onEdit, onDuplicate, onDelete, teamId }) => {
  const menuItems: MenuProps['items'] = [
    {
      key: 'edit',
      icon: <EditOutlined />,
      label: t.common.edit,
      onClick: (e) => {
        e.domEvent.stopPropagation();
        onEdit?.(agent);
      },
    },
    {
      key: 'duplicate',
      icon: <CopyOutlined />,
      label: '复制',
      onClick: (e) => {
        e.domEvent.stopPropagation();
        onDuplicate?.(agent);
      },
    },
    {
      key: 'delete',
      icon: <DeleteOutlined />,
      label: '删除',
      danger: true,
      onClick: (e) => {
        e.domEvent.stopPropagation();
        onDelete?.(agent);
      },
    },
  ];

  return (
    <Card
      hoverable
      styles={{ body: { padding: 16 } }}
      onClick={() => history.push(teamId ? `/teams/${teamId}/agents/${agent.name}` : `/agents/${agent.name}`)}
    >
      <div style={{ display: 'flex', alignItems: 'flex-start', gap: 12 }}>
        <Avatar src={agent.avatar || undefined} size={40}>
          {agent.name?.[0]?.toUpperCase()}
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
              {agent.name}
            </span>
            <Tag color={STATUS_COLOR[agent.status]}>
              {STATUS_LABEL[agent.status]}
            </Tag>
            <Tag color={VISIBILITY_COLOR[agent.visibility]}>
              {agent.visibility === 'private' ? t.visibility.private : t.visibility.public}
            </Tag>
          </div>
          {agent.description ? (
            <div
              className="text-ellipsis"
              style={{ color: '#909399', fontSize: 13, marginTop: 2 }}
            >
              {agent.description}
            </div>
          ) : null}
          <div style={{ color: '#909399', fontSize: 13, marginTop: 8 }}>
            {t.common.todayCalls.replace('{count}', '0')}
          </div>
        </div>
        <Dropdown menu={{ items: menuItems }} trigger={['click']} placement="bottomRight">
          <MoreOutlined
            onClick={(e) => e.stopPropagation()}
            style={{ fontSize: 18, color: '#909399' }}
          />
        </Dropdown>
      </div>
    </Card>
  );
};

export default AgentCard;
