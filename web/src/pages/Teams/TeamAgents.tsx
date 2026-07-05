import { PageContainer } from '@ant-design/pro-components';
import { Button, Empty, Skeleton } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { history, useParams } from '@umijs/max';
import AgentCard from '@/components/agent/AgentCard';
import RoleTag from '@/components/RoleTag';
import { useTeamDetail } from '@/services/api/team';
import { useTeamAgents } from '@/services/api/agent';
import { t } from '@/locales/zh-CN';

/**
 * Team Agents 列表（/teams/:tid/agents）。
 *
 * 从旧 TeamDetail 的 agent Tab 拆出，独立路由页。AgentCard 网格 + 创建按钮。
 * 空态展示「该 Team 暂无 Agent」+ 创建按钮（spec: Agent 列表占位）。
 */
export default function TeamAgents() {
  const params = useParams<{ tid: string }>();
  const tid = params.tid!;
  const { data: team, isLoading } = useTeamDetail(tid);
  const { data: agents, isLoading: agentsLoading } = useTeamAgents(tid);

  if (isLoading) return <Skeleton active paragraph={{ rows: 6 }} />;
  if (!team) {
    return (
      <PageContainer header={{ title: t.team.agents, breadcrumb: {} }}>
        <Empty description="Team 不存在或无权访问" />
      </PageContainer>
    );
  }

  return (
    <PageContainer
      header={{
        title: `${team.name} · ${t.team.agents}`,
        breadcrumb: {},
        tags: <RoleTag role={team.role} />,
        extra: [
          <Button
            key="new"
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => history.push(`/teams/${tid}/agents/new`)}
          >
            {t.team.createAgent}
          </Button>,
        ],
      }}
    >
      {agentsLoading ? (
        <Skeleton active paragraph={{ rows: 4 }} />
      ) : !agents || agents.length === 0 ? (
        <Empty description={t.team.emptyAgents}>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => history.push(`/teams/${tid}/agents/new`)}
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
            <AgentCard key={a.agent_id} agent={a} teamId={tid} />
          ))}
        </div>
      )}
    </PageContainer>
  );
}
