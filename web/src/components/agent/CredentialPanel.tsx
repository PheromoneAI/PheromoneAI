import { useState } from 'react';
import {
  App,
  Button,
  Card,
  Drawer,
  Form,
  Input,
  Popconfirm,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { PlusOutlined, ReloadOutlined, CopyOutlined } from '@ant-design/icons';
import {
  useTokenList,
  useCreateToken,
  useRevokeToken,
  useAccessKey,
  useVerificationToken,
  useRevealSecretKey,
  useResetAKSK,
} from '@/services/api/agentCredentials';
import OneTimeSecretModal from './OneTimeSecretModal';
import { t } from '@/locales/zh-CN';

interface CredentialPanelProps {
  agentName: string;
  /** 网关对外域名（curl 示例用），v0.1 默认占位 */
  gatewayBaseURL?: string;
}

/**
 * Agent 凭证管理面板（ApiTab 主体）。
 *
 * 区块 1：Bearer Token 列表 + 创建（一次性展示）+ 吊销
 * 区块 2：AK/SK —— 显示 AK 全文 + 查看 SK（二次验证）+ 重置
 * 区块 3：curl 调用示例（Bearer / HMAC 切换）
 *
 * reveal/reset SK 流程（v0.1 简化）：直接调 POST /api/auth/verification-token
 * 拿短 token，再调 /access-key/reveal|reset。后端校验 JWT 5min 新鲜度，失败提示重新登录。
 */
export default function CredentialPanel({
  agentName,
  gatewayBaseURL = 'https://api.pheromoneai.example.com',
}: CredentialPanelProps) {
  const { message } = App.useApp();
  const { data: tokenData, isLoading } = useTokenList(agentName);
  const { data: accessKey } = useAccessKey(agentName);
  const createToken = useCreateToken(agentName);
  const revokeToken = useRevokeToken(agentName);
  const verificationToken = useVerificationToken();
  const revealSK = useRevealSecretKey(agentName);
  const resetAKSK = useResetAKSK(agentName);

  const [createOpen, setCreateOpen] = useState(false);
  const [createForm] = Form.useForm();
  const [newToken, setNewToken] = useState<string | null>(null);
  const [revealedSK, setRevealedSK] = useState<string | null>(null);
  const [curlTab, setCurlTab] = useState<'bearer' | 'hmac'>('bearer');

  const handleCreateToken = async () => {
    const values = await createForm.validateFields();
    const scopes = values.scopes
      ? String(values.scopes)
          .split(',')
          .map((s: string) => s.trim())
          .filter(Boolean)
      : undefined;
    const res = await createToken.mutateAsync({
      name: values.name,
      scopes,
      expires_at: values.expires_at,
    });
    setNewToken(res.token);
    setCreateOpen(false);
    createForm.resetFields();
    message.success('Token 已创建，请立即复制');
  };

  const handleReveal = async () => {
    try {
      const vt = await verificationToken.mutateAsync();
      const res = await revealSK.mutateAsync({ verification_token: vt.verification_token });
      setRevealedSK(res.secret_key);
    } catch {
      message.error('查看 SK 失败，请重新登录后再试（需 5 分钟内认证）');
    }
  };

  const handleReset = async () => {
    try {
      const vt = await verificationToken.mutateAsync();
      const res = await resetAKSK.mutateAsync({ verification_token: vt.verification_token });
      setRevealedSK(res.secret_key);
      message.success('AK/SK 已重置，请立即复制新 SK');
    } catch {
      message.error('重置失败，请重新登录后再试');
    }
  };

  const ak = accessKey?.access_key ?? tokenData?.access_key?.access_key ?? '';
  const bearerCurl = `curl -X POST ${gatewayBaseURL}/api/v1/agents/${agentName}/runs/wait \\
  -H "Authorization: Bearer <YOUR_BEARER_TOKEN>" \\
  -H "Content-Type: application/json" \\
  -d '{"input":[{"role":"user","content":"你好"}]}'`;

  const hmacCurl = `curl -X POST ${gatewayBaseURL}/api/v1/agents/${agentName}/runs/wait \\
  -H "X-Agent-Id: ${ak || '<YOUR_ACCESS_KEY>'}" \\
  -H "X-Timestamp: <UTC_SECONDS>" \\
  -H "X-Nonce: <RANDOM_NONCE>" \\
  -H "X-Signature: <HMAC_SHA256(body||ts||nonce, SECRET_KEY)>" \\
  -H "Content-Type: application/json" \\
  -d '{"input":[{"role":"user","content":"你好"}]}'`;

  const columns = [
    { title: '名称', dataIndex: 'name' },
    { title: '前缀', dataIndex: 'token_prefix', render: (v: string) => <code>{v}</code> },
    {
      title: 'Scopes',
      dataIndex: 'scopes',
      render: (v: string[]) => v?.map((s) => <Tag key={s}>{s}</Tag>) ?? '全部',
    },
    { title: '创建时间', dataIndex: 'created_at' },
    { title: '最近使用', dataIndex: 'last_used_at', render: (v: string) => v || '—' },
    { title: '过期时间', dataIndex: 'expires_at', render: (v: string) => v || '永不' },
    {
      title: t.common.operations,
      render: (_: unknown, row: API.BearerToken) =>
        row.revoked_at ? (
          <Tag>已吊销</Tag>
        ) : (
          <Popconfirm
            title="确认吊销该 Token？"
            onConfirm={() => revokeToken.mutate(row.id)}
          >
            <Button type="link" danger size="small">
              吊销
            </Button>
          </Popconfirm>
        ),
    },
  ];

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      {/* 区块 1：Bearer Token */}
      <Card title="Bearer Token" size="small">
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => setCreateOpen(true)}
          style={{ marginBottom: 12 }}
        >
          创建 Token
        </Button>
        <Table<API.BearerToken>
          rowKey="id"
          columns={columns}
          dataSource={tokenData?.tokens ?? []}
          loading={isLoading}
          size="middle"
          pagination={false}
        />
      </Card>

      {/* 区块 2：AK/SK */}
      <Card title="Access Key / Secret Key" size="small">
        <Space orientation="vertical" style={{ width: '100%' }} size="small">
          <div>
            <Typography.Text type="secondary">Access Key：</Typography.Text>
            <Typography.Text copyable code>
              {ak || '尚未生成（首次发布后自动创建）'}
            </Typography.Text>
          </div>
          <Space>
            <Button icon={<CopyOutlined />} onClick={handleReveal} loading={revealSK.isPending || verificationToken.isPending}>
              查看 SK
            </Button>
            <Popconfirm title="重置后旧 SK 立即失效，确认？" onConfirm={handleReset}>
              <Button danger icon={<ReloadOutlined />} loading={resetAKSK.isPending || verificationToken.isPending}>
                重置 AK/SK
              </Button>
            </Popconfirm>
          </Space>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            Secret Key 仅在创建/重置时一次性展示，查看需 5 分钟内重新认证。
          </Typography.Text>
        </Space>
      </Card>

      {/* 区块 3：curl 示例 */}
      <Card title="调用示例" size="small">
        <Space style={{ marginBottom: 8 }}>
          <Button
            type={curlTab === 'bearer' ? 'primary' : 'default'}
            size="small"
            onClick={() => setCurlTab('bearer')}
          >
            Bearer
          </Button>
          <Button
            type={curlTab === 'hmac' ? 'primary' : 'default'}
            size="small"
            onClick={() => setCurlTab('hmac')}
          >
            HMAC
          </Button>
          <Button
            size="small"
            icon={<CopyOutlined />}
            onClick={() => {
              navigator.clipboard?.writeText(curlTab === 'bearer' ? bearerCurl : hmacCurl);
              message.success('已复制');
            }}
          >
            复制完整命令
          </Button>
        </Space>
        <pre
          style={{
            background: '#F5F7FA',
            padding: 12,
            borderRadius: 6,
            fontSize: 12,
            margin: 0,
            overflow: 'auto',
          }}
        >
          {curlTab === 'bearer' ? bearerCurl : hmacCurl}
        </pre>
      </Card>

      {/* 创建 Token Drawer */}
      <Drawer
        title="创建 Bearer Token"
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        width={400}
        extra={
          <Space>
            <Button onClick={() => setCreateOpen(false)}>取消</Button>
            <Button type="primary" loading={createToken.isPending} onClick={handleCreateToken}>
              创建
            </Button>
          </Space>
        }
      >
        <Form form={createForm} layout="vertical">
          <Form.Item name="name" label="名称" rules={[{ required: true, message: '请输入名称' }]}>
            <Input placeholder="如：生产环境调用" />
          </Form.Item>
          <Form.Item name="scopes" label="Scopes（逗号分隔，留空=全部）">
            <Input placeholder="runs:write,runs:read" />
          </Form.Item>
          <Form.Item name="expires_at" label="过期时间（ISO8601，留空=永不）">
            <Input placeholder="2026-12-31T23:59:59Z" />
          </Form.Item>
        </Form>
      </Drawer>

      {/* 一次性 Token 展示 */}
      <OneTimeSecretModal
        open={!!newToken}
        secret={newToken ?? ''}
        title="Bearer Token 已创建"
        onClose={() => setNewToken(null)}
      />

      {/* 一次性 SK 展示 */}
      <OneTimeSecretModal
        open={!!revealedSK}
        secret={revealedSK ?? ''}
        title="Secret Key"
        warning="请立即复制保存，关闭后将无法再次查看"
        onClose={() => setRevealedSK(null)}
      />
    </Space>
  );
}
