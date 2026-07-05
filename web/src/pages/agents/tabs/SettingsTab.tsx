import { Button, Card, Form, Input, InputNumber, Modal, Radio, Space, Switch, App, Typography } from 'antd';
import { useState } from 'react';
import { history } from '@umijs/max';
import {
  useUpdateAgent,
  useDeleteAgent,
  useDisableAgent,
  useArchiveAgent,
} from '@/services/api/agent';
import {
  useQuota,
  useUpdateQuota,
} from '@/services/api/quota';
import { t } from '@/locales/zh-CN';

interface SettingsTabProps {
  name: string;
  agent: API.Agent;
  tid: string;
}

/**
 * 设置 Tab：可见性 / 使用配额 / fallback 模型 / 危险操作 4 区块。
 *
 * - 可见性：改 Public 二次确认
 * - 配额：启用 + soft_limit + 4 维度 InputNumber，「查看使用统计」跳 /agents/:name/quota/usage
 * - 危险操作：停用/归档/删除（删除二次输入 name 确认）
 */
export default function SettingsTab({ name, agent, tid }: SettingsTabProps) {
  const { message } = App.useApp();
  const updateAgent = useUpdateAgent(name);
  const deleteAgent = useDeleteAgent(name);
  const disableAgent = useDisableAgent(name);
  const archiveAgent = useArchiveAgent(name);
  const { data: quota, isLoading: quotaLoading } = useQuota(name);
  const updateQuota = useUpdateQuota(name);

  const [visibility, setVisibility] = useState(agent.visibility);
  const [quotaForm] = Form.useForm();
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteConfirm, setDeleteConfirm] = useState('');

  const handleVisibilityChange = async (v: 'private' | 'public') => {
    if (v === 'public') {
      Modal.confirm({
        title: '确认改为公开？',
        content: '该 Agent 将对全平台可见，任何用户都可调用。',
        onOk: async () => {
          await updateAgent.mutateAsync({ visibility: v });
          setVisibility(v);
          message.success('可见性已更新');
        },
      });
    } else {
      await updateAgent.mutateAsync({ visibility: v });
      setVisibility(v);
      message.success('可见性已更新');
    }
  };

  const handleQuotaSave = async () => {
    const values = await quotaForm.validateFields();
    await updateQuota.mutateAsync(values as API.QuotaConfig);
    message.success('配额已更新');
  };

  const handleDelete = async () => {
    if (deleteConfirm !== name) {
      message.error('输入的名称不匹配');
      return;
    }
    await deleteAgent.mutateAsync();
    message.success('Agent 已删除');
    history.push('/teams');
  };

  return (
    <Space orientation="vertical" style={{ width: '100%' }} size="middle">
      {/* 可见性 */}
      <Card title="可见性" size="small">
        <Radio.Group
          value={visibility}
          onChange={(e) => handleVisibilityChange(e.target.value as 'private' | 'public')}
        >
          <Radio value="private">{t.visibility.private}（仅 Team 内）</Radio>
          <Radio value="public">{t.visibility.public}（全平台可见）</Radio>
        </Radio.Group>
      </Card>

      {/* 使用配额 */}
      <Card
        title="使用配额"
        size="small"
        extra={
          <Button size="small" onClick={() => history.push(`/teams/${tid}/agents/${name}/quota/usage`)}>
            查看使用统计
          </Button>
        }
      >
        <Form
          form={quotaForm}
          layout="vertical"
          initialValues={quota ?? { enabled: false, soft_limit: true, total_tokens_limit: 0, total_tokens_window: 'month', per_user_daily_limit: 0, per_user_hourly_limit: 0, rpm_limit: 0 }}
          disabled={quotaLoading}
        >
          <Space wrap>
            <Form.Item name="enabled" label="启用配额" valuePropName="checked">
              <Switch />
            </Form.Item>
            <Form.Item name="soft_limit" label="软限（超限仅告警不拦截）" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Space>
          <Space wrap>
            <Form.Item name="total_tokens_limit" label="Token 总量上限">
              <InputNumber min={0} style={{ width: 160 }} />
            </Form.Item>
            <Form.Item name="total_tokens_window" label="总量窗口">
              <Radio.Group>
                <Radio value="day">日</Radio>
                <Radio value="week">周</Radio>
                <Radio value="month">月</Radio>
              </Radio.Group>
            </Form.Item>
          </Space>
          <Space wrap>
            <Form.Item name="per_user_daily_limit" label="每用户每日 Token">
              <InputNumber min={0} style={{ width: 160 }} />
            </Form.Item>
            <Form.Item name="per_user_hourly_limit" label="每用户每小时 Token">
              <InputNumber min={0} style={{ width: 160 }} />
            </Form.Item>
            <Form.Item name="rpm_limit" label="RPM（每分钟请求数）">
              <InputNumber min={0} style={{ width: 120 }} />
            </Form.Item>
          </Space>
          <Button type="primary" loading={updateQuota.isPending} onClick={handleQuotaSave}>
            保存配额
          </Button>
        </Form>
      </Card>

      {/* 危险操作 */}
      <Card title="危险操作" size="small">
        <Space orientation="vertical">
          <Typography.Text type="secondary">
            停用 / 归档 / 删除 Agent。删除为软删除，不可恢复。
          </Typography.Text>
          <Space>
            <Button
              loading={disableAgent.isPending}
              disabled={agent.status !== 'published'}
              onClick={() => disableAgent.mutate()}
            >
              停用
            </Button>
            <Button
              loading={archiveAgent.isPending}
              disabled={agent.status === 'archived'}
              onClick={() => archiveAgent.mutate()}
            >
              归档
            </Button>
            <Button danger onClick={() => setDeleteOpen(true)}>
              删除 Agent
            </Button>
          </Space>
        </Space>
      </Card>

      <Modal
        title="删除 Agent"
        open={deleteOpen}
        onCancel={() => setDeleteOpen(false)}
        onOk={handleDelete}
        okText="确认删除"
        okButtonProps={{ danger: true, disabled: deleteConfirm !== name }}
        confirmLoading={deleteAgent.isPending}
      >
        <p>请输入 Agent 名称 <code>{name}</code> 以确认删除：</p>
        <Input value={deleteConfirm} onChange={(e) => setDeleteConfirm(e.target.value)} placeholder={name} />
      </Modal>
    </Space>
  );
}
