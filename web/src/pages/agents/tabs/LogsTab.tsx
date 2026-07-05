import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { Button, Tag, Space } from 'antd';
import { CopyOutlined } from '@ant-design/icons';
import { App } from 'antd';
import { useState } from 'react';
import { useRunList } from '@/services/api/runs';
import RunDetailDrawer from '@/components/agent/RunDetailDrawer';
import { history } from '@umijs/max';
import { t } from '@/locales/zh-CN';

interface LogsTabProps {
  name: string;
  tid: string;
}

const STATUS_COLOR: Record<string, string> = {
  success: 'green',
  failed: 'red',
  cancelled: 'default',
  timeout: 'orange',
  interrupted: 'blue',
  pending: 'default',
  running: 'processing',
};

/**
 * 日志 Tab：run 调用历史 ProTable + 详情抽屉。
 *
 * 列：created_at / run_id（复制）/ source / status / duration_ms / total_tokens / caller / 操作。
 * 过滤：status / source。默认最近 7 天倒序。
 * 数据源：GET /api/agents/:name/runs（add-web-agent-detail-tabs 新增 admin 侧 list 端点）。
 */

/** 从 run.input（[{role,content}] 结构）提取第一条 user 消息文本 */
function extractFirstUserText(input: unknown): string {
  if (!Array.isArray(input)) return '';
  for (const m of input) {
    if (m && typeof m === 'object' && (m as { role?: string }).role === 'user') {
      return String((m as { content?: string }).content ?? '');
    }
  }
  return '';
}

export default function LogsTab({ name, tid }: LogsTabProps) {
  const { message } = App.useApp();
  const [page, setPage] = useState(1);
  const [filters, setFilters] = useState<{ status?: string; source?: string }>({});
  const [detailRunID, setDetailRunID] = useState<string | null>(null);
  const { data, isLoading } = useRunList(name, { ...filters, page, page_size: 20 });

  const columns: ProColumns<API.RunListItem>[] = [
    { title: '创建时间', dataIndex: 'created_at', width: 180 },
    {
      title: 'Run ID',
      dataIndex: 'run_id',
      width: 200,
      render: (_, row) => (
        <Space>
          <code style={{ fontSize: 12 }}>{row.run_id.slice(0, 16)}…</code>
          <Button
            type="text"
            size="small"
            icon={<CopyOutlined />}
            onClick={() => {
              navigator.clipboard?.writeText(row.run_id);
              message.success('已复制');
            }}
          />
        </Space>
      ),
    },
    { title: '来源', dataIndex: 'source', width: 90 },
    {
      title: '状态',
      dataIndex: 'status',
      width: 100,
      render: (_, row) => <Tag color={STATUS_COLOR[row.status] ?? 'default'}>{row.status}</Tag>,
    },
    { title: '耗时(ms)', dataIndex: 'duration_ms', width: 100 },
    { title: 'Tokens', dataIndex: 'total_tokens', width: 90 },
    {
      title: '调用方',
      dataIndex: 'caller_agent_id',
      width: 140,
      render: (v) => (v ? <code style={{ fontSize: 12 }}>{String(v).slice(0, 16)}…</code> : '—'),
    },
    {
      title: t.common.operations,
      width: 80,
      render: (_, row) => (
        <Button type="link" size="small" onClick={() => setDetailRunID(row.run_id)}>
          详情
        </Button>
      ),
    },
  ];

  return (
    <>
      <ProTable<API.RunListItem>
        rowKey="run_id"
        columns={columns}
        dataSource={data?.items ?? []}
        loading={isLoading}
        size="middle"
        pagination={{
          current: page,
          pageSize: 20,
          total: data?.total ?? 0,
          onChange: setPage,
        }}
        search={{
          filterType: 'light',
        }}
        form={{
          onValuesChange: (_, all) => {
            setFilters({ status: all.status, source: all.source });
            setPage(1);
          },
        }}
        options={false}
      />
      <RunDetailDrawer
        agentName={name}
        runID={detailRunID}
        open={!!detailRunID}
        onClose={() => setDetailRunID(null)}
        onCopyToSandbox={(input) => {
          // 把 input 传给 TestTab：v0.1 用 query string 携带第一条 user 消息
          const text = extractFirstUserText(input);
          history.push(`/teams/${tid}/agents/${name}/test?prefill=${encodeURIComponent(text)}`);
        }}
      />
    </>
  );
}
