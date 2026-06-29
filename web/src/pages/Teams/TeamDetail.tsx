import { PageContainer } from '@ant-design/pro-components';
import { Button, Empty, Skeleton, Tabs } from 'antd';
import {
  RobotOutlined,
  TeamOutlined,
  CloudServerOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { useParams, history } from '@umijs/max';
import { useState } from 'react';
import AgentCard from '@/components/agent/AgentCard';
import RoleTag from '@/components/RoleTag';
import TeamMembers from './TeamMembers';
import TeamModels from './TeamModels';
import TeamSettings from './TeamSettings';
import { useTeamDetail } from '@/services/api/team';
import { useTeamAgents } from '@/services/api/agent';
import { t } from '@/locales/zh-CN';

/**
 * Team 详情（/teams/:tid）。
 *
 * 4 Tab：Agent / 成员 / 模型 / 设置，按权限隐藏：
 * - 默认 Tab = Agent
 * - 成员 / 模型 Tab 在 owner/admin 可见
 * - 设置 Tab 仅 owner 可见
 */
export default function TeamDetail() {
  const params = useParams<{ tid: string }>();
  const tid = params.tid!;
  const { data: team, isLoading } = useTeamDetail(tid);
  const { data: agents, isLoading: agentsLoading } = useTeamAgents(tid);
  const [activeTab, setActiveTab] = useState('agent');

  if (isLoading) return <Skeleton active paragraph={{ rows: 6 }} />;
  if (!team) {
    return (
      <PageContainer header={{ title: t.team.emptyAgents, breadcrumb: {} }}>
        <Empty description="Team 不存在或无权访问" />
      </PageContainer>
    );
  }

  const myRole = team.role;
  const canManage = myRole === 'owner' || myRole === 'admin';

  const tabItems = [
    {
      key: 'agent',
      label: (
        <span>
          <RobotOutlined /> {t.team.agents}
        </span>
      ),
      children: (
        <div>
          {agentsLoading ? (
            <Skeleton active paragraph={{ rows: 4 }} />
          ) : !agents || agents.length === 0 ? (
            <Empty description={t.team.emptyAgents}>
              <Button
                type="primary"
                onClick={() =>
                  history.push(`/agents/new?team_id=${tid}`)
                }
              >
                {t.team.createAgent}
              </Button>
            </Empty>
          ) : (
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))',
                gap: 16,
              }}
            >
              {agents.map((a) => (
                <AgentCard key={a.agent_id} agent={a} />
              ))}
            </div>
          )}
        </div>
      ),
    },
    ...(canManage
      ? [
          {
            key: 'members',
            label: (
              <span>
                <TeamOutlined /> {t.team.members}
              </span>
            ),
            children: <TeamMembers tid={tid} embedded />,
          },
          {
            key: 'models',
            label: (
              <span>
                <CloudServerOutlined /> {t.team.models}
              </span>
            ),
            children: <TeamModels tid={tid} embedded />,
          },
        ]
      : []),
    ...(myRole === 'owner'
      ? [
          {
            key: 'settings',
            label: (
              <span>
                <SettingOutlined /> {t.team.settings}
              </span>
            ),
            children: <TeamSettings tid={tid} />,
          },
        ]
      : []),
  ];

  return (
    <PageContainer
      header={{
        title: team.name,
        breadcrumb: {},
        tags: <RoleTag role={myRole} />,
      }}
    >
      {team.description ? (
        <p style={{ color: '#909399', marginTop: -8, marginBottom: 16 }}>
          {team.description}
        </p>
      ) : null}
      <Tabs
        activeKey={activeTab}
        onChange={setActiveTab}
        items={tabItems}
      />
    </PageContainer>
  );
}
