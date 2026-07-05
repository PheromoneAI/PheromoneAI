import { PageContainer } from '@ant-design/pro-components';
import {
  App,
  Button,
  Card,
  Empty,
  Form,
  Input,
  Modal,
  Select,
  Skeleton,
  Space,
  Switch,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import {
  PlusOutlined,
  CloudServerOutlined,
  EditOutlined,
  DeleteOutlined,
} from '@ant-design/icons';
import { useEffect, useState } from 'react';
import {
  useMCPList,
  useCreateMCP,
  useDeleteMCP,
  useUpdateMCP,
} from '@/services/api/mcp';
import ReviewStatusTag from '@/components/ReviewStatusTag';
import { t } from '@/locales/zh-CN';

/**
 * MCP Hub（/mcp-servers）。形态同 Skill Hub。
 *
 * - 已发布 tab：GET /api/mcp-servers（published AND enabled）
 * - 我上传的 tab：?scope=mine，本人全状态
 * - 上传弹窗：name/transport_type/command/url/headers/env 表单 → POST /api/mcp-servers（JSON）
 */

const TRANSPORT_OPTIONS = [
  { label: 'stdio', value: 'stdio' },
  { label: 'sse', value: 'sse' },
  { label: 'streamable_http', value: 'streamable_http' },
];

export default function MCPServers() {
  const { message } = App.useApp();
  const [tab, setTab] = useState('published');
  const [uploadOpen, setUploadOpen] = useState(false);
  const [editTarget, setEditTarget] = useState<API.MCPServer | null>(null);

  const publishedQ = useMCPList();
  const mineQ = useMCPList({ scope: 'mine' });
  const createMCP = useCreateMCP();
  const deleteMCP = useDeleteMCP();
  const updateMCP = useUpdateMCP();

  const isLoading = tab === 'published' ? publishedQ.isLoading : mineQ.isLoading;
  const list = tab === 'published' ? publishedQ.data ?? [] : mineQ.data ?? [];
  const mine = tab === 'mine';

  const handleDelete = (m: API.MCPServer) => {
    deleteMCP.mutate(
      { id: m.mcp_server_id, force: false },
      {
        onSuccess: () => message.success(t.hub.deleteSuccess),
        onError: (err) => {
          if (err.message?.includes('resource_in_use')) {
            message.error('该 MCP 被 Agent 引用，无法删除');
          }
        },
      },
    );
  };

  const renderCard = (m: API.MCPServer) => {
    const canEdit = mine && m.status === 'pending';
    return (
      <Card
        key={m.mcp_server_id}
        hoverable
        size="small"
        title={
          <Space>
            <CloudServerOutlined style={{ color: '#1677FF' }} />
            <Typography.Text strong>{m.name}</Typography.Text>
            <Tag>{m.transport_type}</Tag>
          </Space>
        }
        extra={mine ? <ReviewStatusTag status={m.status} /> : null}
      >
        <Typography.Paragraph
          type="secondary"
          ellipsis={{ rows: 3 }}
          style={{ marginBottom: 8 }}
        >
          {m.description || '—'}
        </Typography.Paragraph>
        {m.transport_type === 'stdio' && m.command ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            command: {m.command}
          </Typography.Text>
        ) : m.server_url ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {m.server_url}
          </Typography.Text>
        ) : null}
        {mine && m.status === 'rejected' && m.reject_reason ? (
          <Typography.Text type="danger" style={{ fontSize: 12, display: 'block' }}>
            驳回原因：{m.reject_reason}
          </Typography.Text>
        ) : null}
        {canEdit ? (
          <Space style={{ marginTop: 8 }}>
            <Button size="small" icon={<EditOutlined />} onClick={() => setEditTarget(m)}>
              {t.common.edit}
            </Button>
            <Button
              size="small"
              danger
              icon={<DeleteOutlined />}
              onClick={() => handleDelete(m)}
            >
              删除
            </Button>
          </Space>
        ) : null}
      </Card>
    );
  };

  return (
    <PageContainer
      header={{ title: t.hub.mcpTitle, breadcrumb: {} }}
      extra={[
        <Button
          key="upload"
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => setUploadOpen(true)}
        >
          {t.hub.upload}
        </Button>,
      ]}
    >
      <p style={{ color: '#909399', marginTop: -8, marginBottom: 16 }}>
        {t.hub.mcpSubtitle}
      </p>

      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          { key: 'published', label: t.hub.tabPublished },
          { key: 'mine', label: t.hub.tabMine },
        ]}
      />

      {isLoading ? (
        <Skeleton active paragraph={{ rows: 4 }} />
      ) : list.length === 0 ? (
        <Empty description={mine ? t.hub.mineEmpty : t.common.empty} />
      ) : (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))',
            gap: 16,
          }}
        >
          {list.map((m) => renderCard(m))}
        </div>
      )}

      <MCPFormModal
        open={uploadOpen}
        mode="create"
        onOpenChange={setUploadOpen}
        loading={createMCP.isPending}
        onSubmit={async (body) => {
          await createMCP.mutateAsync(body);
          message.success(t.hub.uploadSuccess);
        }}
      />

      <MCPFormModal
        open={!!editTarget}
        mode="edit"
        initial={editTarget}
        onOpenChange={(o) => !o && setEditTarget(null)}
        loading={updateMCP.isPending}
        onSubmit={async (body) => {
          if (!editTarget) return;
          await updateMCP.mutateAsync({ id: editTarget.mcp_server_id, body });
          message.success(t.hub.editSuccess);
        }}
      />
    </PageContainer>
  );
}

/** MCP 创建/编辑弹窗（JSON 表单） */
function MCPFormModal(props: {
  open: boolean;
  mode: 'create' | 'edit';
  initial?: API.MCPServer | null;
  loading: boolean;
  onOpenChange: (o: boolean) => void;
  onSubmit: (body: API.CreateMCPServerRequest) => Promise<void>;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<API.CreateMCPServerRequest & { argsText: string; headersText: string; envText: string }>();
  const [transport, setTransport] = useState<string>('stdio');

  useEffect(() => {
    if (props.open) {
      const init = props.initial;
      form.setFieldsValue({
        name: init?.name ?? '',
        description: init?.description ?? '',
        transport_type: init?.transport_type ?? 'stdio',
        command: init?.command ?? '',
        server_url: init?.server_url ?? '',
        argsText: init?.args ? JSON.stringify(init.args, null, 2) : '[]',
        headersText: init?.headers ? JSON.stringify(init.headers, null, 2) : '{}',
        envText: init?.env ? JSON.stringify(init.env, null, 2) : '{}',
        callback_enabled: init?.callback_enabled ?? false,
        tool_search_enabled: init?.tool_search_enabled ?? false,
      });
      setTransport(init?.transport_type ?? 'stdio');
    }
  }, [props.open, props.initial, form]);

  const handleOk = async () => {
    try {
      const values = await form.validateFields();
      let args: unknown[] = [];
      let headers: Record<string, unknown> = {};
      let env: Record<string, unknown> = {};
      try {
        args = values.argsText ? JSON.parse(values.argsText) : [];
      } catch {
        message.error('参数 JSON 格式错误');
        return;
      }
      try {
        headers = values.headersText ? JSON.parse(values.headersText) : {};
      } catch {
        message.error('Headers JSON 格式错误');
        return;
      }
      try {
        env = values.envText ? JSON.parse(values.envText) : {};
      } catch {
        message.error('环境变量 JSON 格式错误');
        return;
      }
      const body: API.CreateMCPServerRequest = {
        name: values.name,
        description: values.description || undefined,
        transport_type: values.transport_type,
        command: values.command || undefined,
        args,
        env,
        server_url: values.server_url || undefined,
        headers,
        callback_enabled: values.callback_enabled,
        tool_search_enabled: values.tool_search_enabled,
      };
      await props.onSubmit(body);
      props.onOpenChange(false);
    } catch {
      // validateFields 失败（缺必填）由表单自身提示
    }
  };

  return (
    <Modal
      title={props.mode === 'create' ? t.hub.uploadMCP : t.common.edit}
      open={props.open}
      onCancel={() => props.onOpenChange(false)}
      onOk={handleOk}
      confirmLoading={props.loading}
      destroyOnHidden
      width={560}
    >
      <Form form={form} layout="vertical">
        <Form.Item
          name="name"
          label={t.hub.mcpName}
          rules={[{ required: true, message: '请输入名称' }]}
        >
          <Input />
        </Form.Item>
        <Form.Item name="description" label={t.hub.mcpDescription}>
          <Input />
        </Form.Item>
        <Form.Item
          name="transport_type"
          label={t.hub.mcpTransport}
          rules={[{ required: true }]}
        >
          <Select
            options={TRANSPORT_OPTIONS}
            onChange={(v) => setTransport(v)}
          />
        </Form.Item>
        {transport === 'stdio' ? (
          <Form.Item
            name="command"
            label={t.hub.mcpCommand}
            rules={[{ required: true, message: 'stdio 需要填写 command' }]}
          >
            <Input placeholder={t.hub.mcpCommandPlaceholder} />
          </Form.Item>
        ) : (
          <Form.Item
            name="server_url"
            label={t.hub.mcpServerUrl}
            rules={[
              { required: true, message: '需要填写 server URL' },
              {
                pattern: /^https?:\/\//,
                message: '须为 http(s):// 开头的 URL',
              },
            ]}
          >
            <Input placeholder={t.hub.mcpServerUrlPlaceholder} />
          </Form.Item>
        )}
        <Form.Item name="argsText" label={t.hub.mcpArgs}>
          <Input.TextArea autoSize={{ minRows: 2 }} style={{ fontFamily: 'monospace' }} />
        </Form.Item>
        <Form.Item name="headersText" label={t.hub.mcpHeaders} extra={t.hub.mcpHeadersHint}>
          <Input.TextArea autoSize={{ minRows: 2 }} style={{ fontFamily: 'monospace' }} />
        </Form.Item>
        <Form.Item name="envText" label={t.hub.mcpEnv}>
          <Input.TextArea autoSize={{ minRows: 2 }} style={{ fontFamily: 'monospace' }} />
        </Form.Item>
        <Space>
          <Form.Item name="callback_enabled" valuePropName="checked" noStyle>
            <Switch />
          </Form.Item>
          <Typography.Text>{t.hub.mcpCallbackEnabled}</Typography.Text>
        </Space>
        <br />
        <Space style={{ marginTop: 8 }}>
          <Form.Item name="tool_search_enabled" valuePropName="checked" noStyle>
            <Switch />
          </Form.Item>
          <Typography.Text>{t.hub.mcpToolSearchEnabled}</Typography.Text>
        </Space>
      </Form>
    </Modal>
  );
}
