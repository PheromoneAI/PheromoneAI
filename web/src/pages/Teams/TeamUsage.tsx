import { PageContainer, StatisticCard } from '@ant-design/pro-components';
import { Empty, Skeleton, Table, Tag, Typography } from 'antd';
import type { ProColumns } from '@ant-design/pro-components';
import { useParams } from '@umijs/max';
import RoleTag from '@/components/RoleTag';
import { useTeamDetail, useTeamUsage } from '@/services/api/team';
import { t } from '@/locales/zh-CN';

/**
 * Team 用量（/teams/:tid/usage，软依赖 add-team-usage-aggregation）。
 *
 * 总调用 / 总 Token 统计 + 各 Agent 用量表 + 趋势。member+ 可见。
 * 后端未启用 usage 聚合时端点不存在（503/404），展示空态。
 */
export default function TeamUsage() {
  const params = useParams<{ tid: string }>();
  const tid = params.tid!;
  const { data: team, isLoading } = useTeamDetail(tid);
  const { data: usage, isLoading: usageLoading, isError } = useTeamUsage(tid);

  if (isLoading) return <Skeleton active paragraph={{ rows: 6 }} />;
  if (!team) {
    return (
      <PageContainer header={{ title: t.team.usage, breadcrumb: {} }}>
        <Empty description="Team 不存在或无权访问" />
      </PageContainer>
    );
  }

  const columns: ProColumns<API.TeamUsageResponse['agents'][number]>[] = [
    { title: 'Agent', dataIndex: 'name' },
    {
      title: '调用次数',
      dataIndex: 'calls',
      sorter: (a, b) => a.calls - b.calls,
    },
    {
      title: '总 Token',
      dataIndex: 'total_tokens',
      sorter: (a, b) => a.total_tokens - b.total_tokens,
    },
    {
      title: '当前 RPM',
      dataIndex: 'rpm_current',
      render: (_v, row) =>
        row.rpm_current > 0 ? (
          <Tag color="blue">{row.rpm_current}</Tag>
        ) : (
          <Typography.Text type="secondary">0</Typography.Text>
        ),
    },
    {
      title: 'RPM 限额',
      dataIndex: 'quota_limit',
      render: (v) => (v && Number(v) > 0 ? v : '不限'),
    },
  ];

  return (
    <PageContainer
      header={{
        title: `${team.name} · ${t.team.usage}`,
        breadcrumb: {},
        tags: <RoleTag role={team.role} />,
      }}
    >
      {usageLoading ? (
        <Skeleton active paragraph={{ rows: 6 }} />
      ) : isError || !usage ? (
        <Empty description="用量聚合未启用或暂无数据" />
      ) : (
        <>
          <StatisticCard.Group direction="row" style={{ marginBottom: 16 }}>
            <StatisticCard
              statistic={{ title: '总调用次数', value: usage.total_calls }}
            />
            <StatisticCard.Divider />
            <StatisticCard
              statistic={{ title: '总 Token', value: usage.total_tokens }}
            />
            <StatisticCard.Divider />
            <StatisticCard
              statistic={{
                title: '统计窗口',
                value: `${usage.window_days} 天`,
              }}
            />
          </StatisticCard.Group>

          <Table
            rowKey="agent_id"
            size="middle"
            columns={columns as never}
            dataSource={usage.agents}
            pagination={false}
          />
        </>
      )}
    </PageContainer>
  );
}
