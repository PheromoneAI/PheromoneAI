import { PageContainer, StatisticCard } from '@ant-design/pro-components';
import { Button, Card, Empty, Skeleton, Space, Tag, Typography } from 'antd';
import {
  RobotOutlined,
  TeamOutlined,
  PlusOutlined,
  CloudOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { history, useParams } from '@umijs/max';
import RoleTag from '@/components/RoleTag';
import { useTeamDetail } from '@/services/api/team';
import { useTeamAgents } from '@/services/api/agent';
import { t } from '@/locales/zh-CN';

/**
 * Team 概览（/teams/:tid/overview）。
 *
 * 统计卡片（Agent 数 / 成员数）+ 最近活动（最近 Agent）+ 快捷操作。
 */
export default function TeamOverview() {
  const params = useParams<{ tid: string }>();
  const tid = params.tid!;
  const { data: team, isLoading } = useTeamDetail(tid);
  const { data: agents, isLoading: agentsLoading } = useTeamAgents(tid);

  if (isLoading) return <Skeleton active paragraph={{ rows: 6 }} />;
  if (!team) {
    return (
      <PageContainer header={{ title: t.team.emptyAgents, breadcrumb: {} }}>
        <Empty description="Team 不存在或无权访问" />
      </PageContainer>
    );
  }

  const canManage = team.role === 'owner' || team.role === 'admin';
  const recentAgents = (agents ?? []).slice(0, 5);

  return (
    <PageContainer
      header={{
        title: team.name,
        breadcrumb: {},
        tags: <RoleTag role={team.role} />,
      }}
    >
      {team.description ? (
        <p style={{ color: '#909399', marginTop: -8, marginBottom: 16 }}>
          {team.description}
        </p>
      ) : null}

      {/* 统计卡片 */}
      <StatisticCard.Group direction="row" style={{ marginBottom: 16 }}>
        <StatisticCard
          statistic={{
            title: t.team.statAgents,
            value: team.agent_count,
            icon: <RobotOutlined style={{ fontSize: 24, color: '#1677FF' }} />,
          }}
        />
        <StatisticCard.Divider />
        <StatisticCard
          statistic={{
            title: t.team.statMembers,
            value: team.member_count,
            icon: <TeamOutlined style={{ fontSize: 24, color: '#22C55E' }} />,
          }}
        />
      </StatisticCard.Group>

      {/* 快捷操作 */}
      <Card title={t.team.quickActions} size="small" style={{ marginBottom: 16 }}>
        <Space wrap>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => history.push(`/teams/${tid}/agents/new`)}
          >
            {t.team.createAgent}
          </Button>
          <Button icon={<RobotOutlined />} onClick={() => history.push(`/teams/${tid}/agents`)}>
            {t.team.agents}
          </Button>
          {canManage ? (
            <>
              <Button icon={<CloudOutlined />} onClick={() => history.push(`/teams/${tid}/models`)}>
                {t.team.models}
              </Button>
              <Button icon={<TeamOutlined />} onClick={() => history.push(`/teams/${tid}/members`)}>
                {t.team.members}
              </Button>
            </>
          ) : null}
          {team.role === 'owner' ? (
            <Button icon={<SettingOutlined />} onClick={() => history.push(`/teams/${tid}/settings`)}>
              {t.team.settings}
            </Button>
          ) : null}
        </Space>
      </Card>

      {/* 最近活动：最近创建的 Agent */}
      <Card title={t.team.recentActivity} size="small">
        {agentsLoading ? (
          <Skeleton active paragraph={{ rows: 3 }} />
        ) : recentAgents.length === 0 ? (
          <Empty description={t.team.noRecentActivity}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => history.push(`/teams/${tid}/agents/new`)}
            >
              {t.team.createAgent}
            </Button>
          </Empty>
        ) : (
          <Space direction="vertical" style={{ width: '100%' }}>
            {recentAgents.map((a) => (
              <Space
                key={a.agent_id}
                style={{ justifyContent: 'space-between', width: '100%' }}
                onClick={() => history.push(`/agents/${a.name}`)}
              >
                <Space>
                  <RobotOutlined style={{ color: '#909399' }} />
                  <Typography.Text strong>{a.name}</Typography.Text>
                  {a.description ? (
                    <Typography.Text type="secondary">{a.description}</Typography.Text>
                  ) : null}
                </Space>
                <Tag color={a.status === 'published' ? 'green' : 'default'}>
                  {a.status === 'published' ? t.status.published : t.status.draft}
                </Tag>
              </Space>
            ))}
          </Space>
        )}
      </Card>
    </PageContainer>
  );
}
