import { PageContainer } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import {
  App,
  Button,
  Form,
  Input,
  Modal,
  Switch,
  Tag,
} from 'antd';
import { useState } from 'react';
import { useAdminTeams, useAppointOwner } from '@/services/api/admin';
import AdminTabNav from '@/components/AdminTabNav';
import { t } from '@/locales/zh-CN';

/**
 * 平台 Admin 跨 Team 视图（/admin/teams，access: canPlatformAdmin）。
 *
 * ProTable 列：team_id / name / member_count / agent_count / created_at / 操作。
 * 顶部搜索 q + include_deleted 开关。「指派 Owner」弹窗输入 user_id。
 */
export default function AdminTeams() {
  const { message } = App.useApp();
  const [q, setQ] = useState('');
  const [includeDeleted, setIncludeDeleted] = useState(false);
  const [appointTarget, setAppointTarget] = useState<API.Team | null>(null);
  const [appointUid, setAppointUid] = useState('');
  const [form] = Form.useForm();

  const { data, isLoading, refetch } = useAdminTeams({
    q: q || undefined,
    include_deleted: includeDeleted,
  });
  const appointOwner = useAppointOwner();

  const handleAppoint = async () => {
    if (!appointTarget || !appointUid) return;
    appointOwner.mutate(
      { tid: appointTarget.team_id, user_id: appointUid },
      {
        onSuccess: () => {
          message.success(t.admin.appointOwnerSuccess);
          setAppointTarget(null);
          setAppointUid('');
          form.resetFields();
        },
      },
    );
  };

  const columns: ProColumns<API.Team>[] = [
    { title: t.admin.teamID, dataIndex: 'team_id', width: 180, copyable: true },
    { title: t.team.name, dataIndex: 'name' },
    {
      title: t.team.memberUnit,
      dataIndex: 'member_count',
      width: 90,
      search: false,
    },
    {
      title: t.team.agentUnit,
      dataIndex: 'agent_count',
      width: 90,
      search: false,
    },
    {
      title: t.admin.createdAt,
      dataIndex: 'created_at',
      width: 120,
      search: false,
      render: (val) => (val ? new Date(val as string).toLocaleDateString() : '-'),
    },
    {
      title: t.common.operations,
      width: 140,
      search: false,
      render: (_dom, row) => (
        <Button
          type="link"
          size="small"
          onClick={() => {
            setAppointTarget(row);
            setAppointUid('');
          }}
        >
          {t.admin.appointOwner}
        </Button>
      ),
    },
  ];

  return (
    <PageContainer header={{ title: t.admin.teams, breadcrumb: {} }}>
      <AdminTabNav active="teams" />
      <div style={{ marginBottom: 16, display: 'flex', gap: 12, alignItems: 'center' }}>
        <Input.Search
          placeholder={t.admin.search}
          allowClear
          style={{ width: 280 }}
          onSearch={(v) => setQ(v)}
        />
        <span>
          {t.admin.includeDeleted}：
          <Switch
            checked={includeDeleted}
            onChange={(v) => setIncludeDeleted(v)}
          />
        </span>
        <Tag color="blue">{data?.total ?? 0}</Tag>
      </div>

      <ProTable<API.Team>
        rowKey="team_id"
        columns={columns}
        dataSource={data?.items ?? []}
        loading={isLoading}
        search={false}
        pagination={{ pageSize: 20 }}
        size="middle"
        options={{ reload: () => refetch() }}
      />

      <Modal
        title={t.admin.appointOwner}
        open={!!appointTarget}
        onOk={handleAppoint}
        onCancel={() => setAppointTarget(null)}
        confirmLoading={appointOwner.isPending}
        okText={t.common.confirm}
        cancelText={t.common.cancel}
      >
        <Form form={form} layout="vertical">
          <Form.Item label={t.admin.teamID}>
            <Tag>{appointTarget?.team_id}</Tag>
          </Form.Item>
          <Form.Item label={t.team.name}>{appointTarget?.name}</Form.Item>
          <Form.Item label="User ID" required>
            <Input
              placeholder={t.admin.appointOwnerPlaceholder}
              value={appointUid}
              onChange={(e) => setAppointUid(e.target.value)}
            />
          </Form.Item>
        </Form>
      </Modal>
    </PageContainer>
  );
}
