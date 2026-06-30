import {
  ProForm,
  ProFormText,
  ProFormSelect,
  ProFormRadio,
  ProFormDigit,
  ProFormSwitch,
  ProFormDependency,
} from '@ant-design/pro-components';
import { App, Card, Space, Button } from 'antd';
import { useState } from 'react';
import SoulEditor from '@/components/agent/SoulEditor';
import CapabilitiesSelector from '@/components/agent/CapabilitiesSelector';
import AdvancedSection from '@/components/AdvancedSection';
import AvatarUploader from '@/components/AvatarUploader';
import { useUpdateAgent, usePublishAgent } from '@/services/api/agent';
import { useTeamModels } from '@/services/api/teamModel';
import OneTimeSecretModal from '@/components/agent/OneTimeSecretModal';

interface ConfigTabProps {
  name: string;
  agent: API.Agent;
  canWrite: boolean;
}

/**
 * 配置 Tab：ProForm 平面表单，6 分组。
 * visibility 不在此（移到 SettingsTab）。
 * 「保存」→ PATCH /api/agents/:name
 * 「保存并发布」→ PATCH + POST /publish（首次弹凭证 Modal）
 */

/** SoulEditor 受控适配 */
function SoulEditorField(props: { value?: string; onChange?: (v: string) => void }) {
  return <SoulEditor value={props.value} onChange={props.onChange} />;
}

/** extra_config JSON 文本编辑器（v0.1 用 textarea，Monaco 仅 SOUL 用） */
function ExtraConfigField(props: {
  value?: Record<string, unknown>;
  onChange?: (v: Record<string, unknown>) => void;
}) {
  const [text, setText] = useState(() => {
    try {
      return props.value ? JSON.stringify(props.value, null, 2) : '{}';
    } catch {
      return '{}';
    }
  });
  return (
    <Space direction="vertical" style={{ width: '100%' }}>
      <textarea
        style={{
          width: '100%',
          minHeight: 120,
          fontFamily: 'monospace',
          fontSize: 13,
          padding: 8,
          borderRadius: 6,
          border: '1px solid #EBEEF5',
        }}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          try {
            const parsed = JSON.parse(e.target.value);
            props.onChange?.(parsed);
          } catch {
            // 解析失败不回调，保存时由 buildPayload 兜底
          }
        }}
      />
    </Space>
  );
}

export default function ConfigTab({ name, agent, canWrite }: ConfigTabProps) {
  const { message } = App.useApp();
  const { data: models } = useTeamModels(agent.team_id);
  const updateAgent = useUpdateAgent(name);
  const publishAgent = usePublishAgent(name);
  const [credModal, setCredModal] = useState<string | null>(null);

  const modelOptions = (models ?? [])
    .filter((m) => m.enabled)
    .map((m) => ({ label: `${m.name}（${m.provider}/${m.model_name}）`, value: m.name }));

  const buildPayload = (values: Record<string, unknown>): API.UpdateAgentRequest => {
    const caps = values.capabilities as
      | { tool_groups?: string[]; tool_groups_all?: boolean }
      | undefined;
    const payload: API.UpdateAgentRequest = {
      description: values.description as string,
      soul: values.soul as string,
      avatar: values.avatar as string,
      model_name: (values.model_name as string) || undefined,
      thinking_enabled: values.thinking_enabled as boolean,
      reasoning_effort: values.reasoning_effort as string,
      subagent_enabled: values.subagent_enabled as boolean,
      max_concurrent_subagents: values.max_concurrent_subagents as number,
      extra_config: (values.extra_config as Record<string, unknown>) || {},
    };
    if (caps && !caps.tool_groups_all) {
      payload.tool_groups = caps.tool_groups ?? [];
    }
    return payload;
  };

  const handleSave = async (values: Record<string, unknown>) => {
    await updateAgent.mutateAsync(buildPayload(values));
    message.success('配置已保存');
  };

  const handleSaveAndPublish = async (values: Record<string, unknown>) => {
    await updateAgent.mutateAsync(buildPayload(values));
    const pub = await publishAgent.mutateAsync();
    if (pub.secret_key) {
      setCredModal(pub.secret_key);
      message.success('已发布，请保存 Secret Key');
    } else {
      message.success('已发布');
    }
  };

  return (
    <ProForm
      layout="vertical"
      disabled={!canWrite}
      initialValues={{
        name: agent.name,
        description: agent.description,
        avatar: agent.avatar,
        soul: agent.soul,
        model_name: agent.model_name,
        thinking_enabled: agent.thinking_enabled,
        reasoning_effort: agent.reasoning_effort || 'medium',
        subagent_enabled: agent.subagent_enabled,
        max_concurrent_subagents: agent.max_concurrent_subagents || 1,
        extra_config: agent.extra_config,
        capabilities: {
          tool_groups: agent.tool_groups,
          tool_groups_all: agent.tool_groups_all,
          skills: agent.skills,
          mcp_servers: agent.mcp_servers,
        },
      }}
      onFinish={handleSave}
      submitter={{
        render: ({ form }) => [
          <Button
            key="save"
            type="primary"
            loading={updateAgent.isPending}
            onClick={() => form?.submit?.()}
          >
            保存
          </Button>,
          canWrite && agent.status === 'draft' ? (
            <Button
              key="publish"
              loading={updateAgent.isPending || publishAgent.isPending}
              onClick={async () => {
                const values = (await form?.validateFields?.()) as Record<string, unknown>;
                if (values) await handleSaveAndPublish(values);
              }}
            >
              保存并发布
            </Button>
          ) : null,
        ],
      }}
    >
      <Card title="基本信息" size="small" style={{ marginBottom: 16 }}>
        <ProFormText name="name" label="名称" readonly />
        <ProFormText name="description" label="描述" placeholder="一句话介绍" />
        <ProForm.Item name="avatar" label="头像">
          <AvatarUploader shape="square" />
        </ProForm.Item>
      </Card>

      <Card title="SOUL.md" size="small" style={{ marginBottom: 16 }}>
        <ProForm.Item name="soul" label="Agent 灵魂描述">
          <SoulEditorField />
        </ProForm.Item>
      </Card>

      <Card title="模型选择" size="small" style={{ marginBottom: 16 }}>
        <ProFormSelect
          name="model_name"
          label="模型"
          options={modelOptions}
          placeholder="选择 Team 模型"
          allowClear
        />
      </Card>

      <AdvancedSection title="高级选项">
        <Card title="推理参数" size="small" style={{ marginBottom: 16 }}>
          <ProFormSwitch name="thinking_enabled" label="启用 Thinking" />
          <ProFormRadio.Group
            name="reasoning_effort"
            label="推理强度"
            options={[
              { label: 'low', value: 'low' },
              { label: 'medium', value: 'medium' },
              { label: 'high', value: 'high' },
            ]}
          />
        </Card>

        <Card title="能力" size="small" style={{ marginBottom: 16 }}>
          <ProForm.Item name="capabilities" label="Skills / MCP / Tool Groups">
            <CapabilitiesSelector />
          </ProForm.Item>
        </Card>

        <Card title="子代理" size="small" style={{ marginBottom: 16 }}>
          <ProFormSwitch name="subagent_enabled" label="启用子代理" />
          <ProFormDependency name={['subagent_enabled']}>
            {({ subagent_enabled }) =>
              subagent_enabled ? (
                <ProFormDigit
                  name="max_concurrent_subagents"
                  label="最大并发子代理"
                  min={1}
                  max={10}
                />
              ) : null
            }
          </ProFormDependency>
        </Card>

        <Card title="extra_config" size="small">
          <ProForm.Item name="extra_config" label="自定义配置（JSON）">
            <ExtraConfigField />
          </ProForm.Item>
        </Card>
      </AdvancedSection>

      <OneTimeSecretModal
        open={!!credModal}
        secret={credModal ?? ''}
        title="Secret Key（首次发布）"
        onClose={() => setCredModal(null)}
      />
    </ProForm>
  );
}
