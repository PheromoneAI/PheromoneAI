import {
  PageContainer,
  ProForm,
  ProFormText,
  ProFormSelect,
  ProFormRadio,
  ProFormDigit,
  ProFormSwitch,
  StepsForm,
} from '@ant-design/pro-components';
import { App, Button, Result } from 'antd';
import { history, useParams } from '@umijs/max';
import { useState } from 'react';
import SoulEditor, { SOUL_TEMPLATES } from '@/components/agent/SoulEditor';
import CapabilitiesSelector from '@/components/agent/CapabilitiesSelector';
import AdvancedSection from '@/components/AdvancedSection';
import AvatarUploader from '@/components/AvatarUploader';
import { useCreateAgent } from '@/services/api/agent';
import { api } from '@/services/api/client';
import { useTeamModels } from '@/services/api/teamModel';
import { useTeamDetail } from '@/services/api/team';
import { t } from '@/locales/zh-CN';

/**
 * Agent 创建向导（/teams/:tid/agents/new）。
 *
 * 4 步 StepsForm：
 * 1. 基本信息（name 必填 + description + visibility）
 * 2. SOUL.md（SoulEditor + 模板下拉）
 * 3. 模型与能力（model + tool_groups + skills + mcp_servers）
 * 4. 完成（预览 + 「保存草稿」/「保存并发布」）
 *
 * 保存草稿 → POST /api/teams/:tid/agents (status=draft) → 跳 /agents/:name/config
 * 保存并发布 → POST + POST /publish → 首次发布凭证展示 → 跳 /agents/:name/api
 */
/**
 * SoulEditor 作为 ProForm 受控字段的适配器。
 * ProForm.Item 注入 value/onChange，SoulEditor 用它。
 */
function SoulEditorValueField(props: { value?: string; onChange?: (v: string) => void }) {
  return <SoulEditor value={props.value} onChange={props.onChange} height={400} />;
}

export default function AgentNew() {
  const params = useParams<{ tid: string }>();
  const tid = params.tid!;
  const { message } = App.useApp();
  const { data: team } = useTeamDetail(tid);
  const { data: models } = useTeamModels(tid);
  const createAgent = useCreateAgent(tid);

  const [form, setForm] = useState<Record<string, unknown>>({
    visibility: 'private',
    thinking_enabled: false,
    subagent_enabled: false,
    max_concurrent_subagents: 1,
    tool_groups_all: true,
  });
  const [publishing, setPublishing] = useState(false);
  const [credModal, setCredModal] = useState<{ sk: string; bearer: string; name: string } | null>(null);

  const modelOptions = (models ?? [])
    .filter((m) => m.enabled)
    .map((m) => ({ label: `${m.name}（${m.provider}/${m.model_name}）`, value: m.name }));

  const buildPayload = (): API.CreateAgentRequest => {
    const { tool_groups_all, skills, mcp_servers, ...rest } = form as {
      tool_groups_all?: boolean;
      skills?: string[];
      mcp_servers?: string[];
      [k: string]: unknown;
    };
    const payload: API.CreateAgentRequest = { ...(rest as API.CreateAgentRequest) };
    if (!tool_groups_all) {
      payload.tool_groups = form.tool_groups as string[] | undefined;
    }
    void skills;
    void mcp_servers;
    return payload;
  };

  const doCreate = async (publish: boolean) => {
    const payload = buildPayload();
    if (!payload.name) {
      message.error('请填写 Agent 名称');
      return;
    }
    try {
      const created = await createAgent.mutateAsync(payload);
      if (publish) {
        setPublishing(true);
        const pub = await api.post<API.Agent>(`/api/agents/${created.name}/publish`);
        if (pub.secret_key) {
          setCredModal({ sk: pub.secret_key, bearer: pub.default_bearer_token ?? '', name: created.name });
          return;
        }
        message.success('已发布');
        history.push(`/teams/${tid}/agents/${created.name}/api`);
      } else {
        message.success('草稿已保存');
        history.push(`/teams/${tid}/agents/${created.name}/config`);
      }
    } catch {
      // onError 已由全局 mutation onError 提示
    } finally {
      setPublishing(false);
    }
  };

  return (
    <PageContainer
      header={{ title: t.agentDetail.createTitle, breadcrumb: {} }}
      extra={team ? [<span key="team">Team: {team.name}</span>] : []}
    >
      <StepsForm
        submitter={{
          render: (props, dom) => {
            // 最后一步显示保存按钮，其他步骤显示默认的下一步按钮
            if (props.step === 3) {
              return [
                <Button key="draft" onClick={() => doCreate(false)} loading={createAgent.isPending && !publishing}>
                  保存草稿
                </Button>,
                <Button
                  key="publish"
                  type="primary"
                  loading={publishing || (createAgent.isPending && publishing)}
                  onClick={() => doCreate(true)}
                >
                  保存并发布
                </Button>,
              ];
            }
            return dom; // 其他步骤返回默认的下一步按钮
          },
        }}
      >
        {/* Step 1: 基本信息 */}
        <StepsForm.StepForm
          name="basic"
          title="基本信息"
          onFinish={async (values) => {
            setForm((f) => ({ ...f, ...values }));
            return true;
          }}
        >
          <ProFormText
            name="name"
            label="Agent 名称"
            rules={[{ required: true, message: '请输入名称' }, { pattern: /^[a-zA-Z0-9_-]{2,64}$/, message: '仅字母数字下划线连字符，2-64 字符' }]}
            placeholder="如：translate-bot"
          />
          <ProFormText name="description" label="描述" placeholder="一句话介绍" />
          <ProForm.Item name="avatar" label="头像">
            <AvatarUploader shape="square" />
          </ProForm.Item>
          <ProFormRadio.Group
            name="visibility"
            label="可见性"
            options={[
              { label: '私有（仅 Team 内）', value: 'private' },
              { label: '公开（全平台可见）', value: 'public' },
            ]}
          />
        </StepsForm.StepForm>

        {/* Step 2: SOUL.md */}
        <StepsForm.StepForm
          name="soul"
          title="SOUL.md"
          onFinish={async (values) => {
            setForm((f) => ({ ...f, soul: values.soul }));
            return true;
          }}
          initialValues={{ soul: SOUL_TEMPLATES['通用助手'] }}
        >
          <ProForm.Item name="soul" label="SOUL.md（Agent 灵魂描述）">
            <SoulEditorValueField />
          </ProForm.Item>
        </StepsForm.StepForm>

        {/* Step 3: 模型与能力 */}
        <StepsForm.StepForm
          name="capabilities"
          title="模型与能力"
          onFinish={async (values) => {
            setForm((f) => ({
              ...f,
              model_name: values.model_name,
              thinking_enabled: values.thinking_enabled,
              reasoning_effort: values.reasoning_effort,
              subagent_enabled: values.subagent_enabled,
              max_concurrent_subagents: values.max_concurrent_subagents,
              tool_groups: values.capabilities?.tool_groups,
              tool_groups_all: values.capabilities?.tool_groups_all,
              skills: values.capabilities?.skills,
              mcp_servers: values.capabilities?.mcp_servers,
            }));
            return true;
          }}
        >
          <ProFormSelect
            name="model_name"
            label={t.agentDetail.modelOptional}
            options={modelOptions}
            placeholder="选择 Team 模型"
            allowClear
          />
          <AdvancedSection title="高级选项">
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
            <ProFormSwitch name="subagent_enabled" label="启用子代理" />
            <ProFormDigit
              name="max_concurrent_subagents"
              label="最大并发子代理"
              min={1}
              max={10}
              fieldProps={{ defaultValue: 1 }}
            />
            <ProForm.Item name="capabilities" label="能力">
              <CapabilitiesSelector mode="create" />
            </ProForm.Item>
          </AdvancedSection>
        </StepsForm.StepForm>

        {/* Step 4: 完成 */}
        <StepsForm.StepForm name="done" title="完成">
          <Result
            status="info"
            title="确认创建"
            subTitle={`名称：${(form.name as string) ?? '—'}｜模型：${(form.model_name as string) ?? '未选择'}`}
            extra={[]}
          />
        </StepsForm.StepForm>
      </StepsForm>

      {/* 首次发布凭证一次性展示 */}
      {credModal && (
        <Result
          status="success"
          title="Agent 已发布"
          subTitle={
            <div>
              <p>Secret Key（一次性，请立即复制）：</p>
              <code style={{ fontSize: 14 }}>{credModal.sk}</code>
              <p style={{ marginTop: 12 }}>默认 Bearer Token：</p>
              <code style={{ fontSize: 14 }}>{credModal.bearer}</code>
            </div>
          }
          extra={[
            <Button key="go" type="primary" onClick={() => history.push(`/teams/${tid}/agents/${credModal.name}/api`)}>
              前往 API 管理
            </Button>,
          ]}
        />
      )}
    </PageContainer>
  );
}
