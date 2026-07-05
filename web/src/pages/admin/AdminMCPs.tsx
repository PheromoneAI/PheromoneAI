import { PageContainer, ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { App, Button, Drawer, Input, Modal, Popconfirm, Space, Tabs, Tag, Typography } from 'antd';
import { useState } from 'react';
import AdminTabNav from '@/components/AdminTabNav';
import ReviewStatusTag from '@/components/ReviewStatusTag';
import {
  useAdminMCPs,
  useAdminMCPFull,
  useReviewMCP,
  useSetMCPVisibility,
  useAdminDeleteMCP,
} from '@/services/api/admin';
import { t } from '@/locales/zh-CN';

/**
 * Admin MCP 审核（/admin/mcp-servers，仅 is_platform_admin）。
 *
 * 同 AdminSkills。审核 pending 项时可调 GET /api/admin/mcp-servers/:id/full
 * 看完整配置（含解密 headers）。
 */
export default function AdminMCPs() {
  const { message } = App.useApp();
  const [tab, setTab] = useState('pending');
  const [rejectTarget, setRejectTarget] = useState<API.MCPServer | null>(null);
  const [fullTarget, setFullTarget] = useState<API.MCPServer | null>(null);

  const { data, isLoading, refetch } = useAdminMCPs();
  const reviewMCP = useReviewMCP();
  const setVisibility = useSetMCPVisibility();
  const deleteMCP = useAdminDeleteMCP();

  const all = data ?? [];
  const list = tab === 'pending' ? all.filter((m) => m.status === 'pending') : all;

  const handleApprove = (m: API.MCPServer) => {
    reviewMCP.mutate(
      { id: m.mcp_server_id, body: { action: 'approve' } },
      {
        onSuccess: () => message.success(t.admin.approve),
        onError: (err) => {
          if (err.message?.includes('invalid_state')) {
            message.error('该 MCP 不在待审核状态');
          }
        },
      },
    );
  };

  const columns: ProColumns<API.MCPServer>[] = [
    { title: t.hub.mcpName, dataIndex: 'name' },
    {
      title: t.hub.mcpTransport,
      dataIndex: 'transport_type',
      width: 130,
      render: (v) => <Tag>{v as string}</Tag>,
    },
    {
      title: '状态',
      width: 110,
      render: (_v, row) => <ReviewStatusTag status={row.status} enabled={row.enabled} />,
    },
    {
      title: t.common.operations,
      width: 340,
      render: (_v, row) => (
        <Space>
          <Button size="small" onClick={() => setFullTarget(row)}>
            {t.admin.fullConfig}
          </Button>
          {row.status === 'pending' ? (
            <>
              <Button size="small" type="primary" onClick={() => handleApprove(row)}>
                {t.admin.approve}
              </Button>
              <Button size="small" danger onClick={() => setRejectTarget(row)}>
                {t.admin.reject}
              </Button>
            </>
          ) : null}
          {row.status === 'published' ? (
            <Button
              size="small"
              onClick={() =>
                setVisibility.mutate(
                  { id: row.mcp_server_id, enabled: !row.enabled },
                  { onSuccess: () => message.success('已更新') },
                )
              }
            >
              {row.enabled ? t.admin.putOffline : t.admin.putOnline}
            </Button>
          ) : null}
          <Popconfirm
            title={t.admin.forceDeleteConfirm}
            onConfirm={() =>
              deleteMCP.mutate(
                { id: row.mcp_server_id },
                { onSuccess: () => message.success(t.hub.deleteSuccess) },
              )
            }
          >
            <Button size="small" danger>
              {t.admin.forceDelete}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <PageContainer header={{ title: t.admin.mcps, breadcrumb: {} }}>
      <AdminTabNav active="mcp-servers" />
      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          { key: 'pending', label: t.admin.statusPending },
          { key: 'all', label: '全部' },
        ]}
        style={{ marginBottom: 16 }}
      />
      <ProTable<API.MCPServer>
        rowKey="mcp_server_id"
        columns={columns}
        dataSource={list}
        loading={isLoading}
        search={false}
        pagination={{ pageSize: 20 }}
        size="middle"
        options={{ reload: () => refetch() }}
      />
      <RejectModal
        target={rejectTarget}
        onOpenChange={(o) => !o && setRejectTarget(null)}
        onSubmit={async (reason) => {
          if (!rejectTarget) return;
          await reviewMCP.mutateAsync({
            id: rejectTarget.mcp_server_id,
            body: { action: 'reject', reason },
          });
          message.success(t.admin.reject);
        }}
      />
      <FullDrawer target={fullTarget} onOpenChange={(o) => !o && setFullTarget(null)} />
    </PageContainer>
  );
}

/** 驳回原因弹窗 */
function RejectModal(props: {
  target: API.MCPServer | null;
  onOpenChange: (o: boolean) => void;
  onSubmit: (reason: string) => Promise<void>;
}) {
  const [reason, setReason] = useState('');
  return (
    <Modal
      title={t.admin.reject}
      open={!!props.target}
      onCancel={() => props.onOpenChange(false)}
      onOk={async () => {
        await props.onSubmit(reason.trim());
        setReason('');
        props.onOpenChange(false);
      }}
      destroyOnHidden
    >
      <Input.TextArea
        value={reason}
        onChange={(e) => setReason(e.target.value)}
        placeholder={t.admin.rejectReasonPlaceholder}
        autoSize={{ minRows: 2 }}
      />
    </Modal>
  );
}

/** 完整配置抽屉（调 /full 看解密 headers） */
function FullDrawer(props: {
  target: API.MCPServer | null;
  onOpenChange: (o: boolean) => void;
}) {
  const { data, isLoading } = useAdminMCPFull(props.target?.mcp_server_id);
  const m = data;
  return (
    <Drawer
      title={t.admin.fullConfig}
      open={!!props.target}
      onClose={() => props.onOpenChange(false)}
      width={560}
      loading={isLoading}
    >
      {m ? (
        <Space orientation="vertical" style={{ width: '100%' }} size="middle">
          <Field label={t.hub.mcpName} value={m.name} />
          <Field label={t.hub.mcpTransport} value={m.transport_type} />
          {m.command ? <Field label={t.hub.mcpCommand} value={m.command} mono /> : null}
          {m.server_url ? <Field label={t.hub.mcpServerUrl} value={m.server_url} mono /> : null}
          <Field label={t.hub.mcpArgs} value={JSON.stringify(m.args, null, 2)} mono />
          <Field label={t.hub.mcpEnv} value={JSON.stringify(m.env, null, 2)} mono />
          <Field
            label="Headers（脱敏）"
            value={JSON.stringify(m.headers, null, 2)}
            mono
          />
          {m.headers_full ? (
            <Field
              label="Headers（明文，敏感）"
              value={JSON.stringify(m.headers_full, null, 2)}
              mono
              danger
            />
          ) : null}
        </Space>
      ) : null}
    </Drawer>
  );
}

function Field(props: { label: string; value: string; mono?: boolean; danger?: boolean }) {
  return (
    <div>
      <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
        {props.label}
      </Typography.Text>
      <pre
        style={{
          margin: 0,
          padding: 8,
          background: props.danger ? '#FFF1F0' : '#F5F7FA',
          borderRadius: 6,
          fontFamily: props.mono ? 'monospace' : undefined,
          fontSize: 13,
          color: props.danger ? '#EF4444' : undefined,
          whiteSpace: 'pre-wrap',
          wordBreak: 'break-all',
        }}
      >
        {props.value}
      </pre>
    </div>
  );
}
