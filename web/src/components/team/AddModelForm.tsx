import {
  DrawerForm,
  ProFormDigit,
  ProFormSelect,
  ProFormSwitch,
  ProFormText,
} from '@ant-design/pro-components';
import { App } from 'antd';
import { useCreateModel, useUpdateModel } from '@/services/api/teamModel';
import AdvancedSection from '@/components/AdvancedSection';
import { t } from '@/locales/zh-CN';

interface AddModelFormProps {
  tid: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** 传入则为编辑模式 */
  editing?: API.TeamModel;
}

const PROVIDER_OPTIONS = [
  { label: 'Anthropic', value: 'anthropic' },
  { label: 'OpenAI', value: 'openai' },
  { label: 'Qwen', value: 'qwen' },
];

/**
 * 添加/编辑模型 Drawer。
 *
 * 字段：name / provider / model_name / api_base_url / api_key（密码框）/ 默认参数
 * （max_tokens / temperature / top_p / rate_limit_per_min / max_tokens_per_day）/ enabled。
 *
 * 编辑模式：api_key 标签改「重置 API Key」，留空不修改（后端 audit 记 rotate_key）。
 */
export default function AddModelForm({
  tid,
  open,
  onOpenChange,
  editing,
}: AddModelFormProps) {
  const createModel = useCreateModel(tid);
  const updateModel = useUpdateModel(tid);
  const { message } = App.useApp();
  const isEdit = !!editing;

  return (
    <DrawerForm
      title={isEdit ? t.common.edit : t.model.add}
      open={open}
      onOpenChange={onOpenChange}
      drawerProps={{ destroyOnHidden: true, width: 480 }}
      initialValues={
        isEdit && editing
          ? {
              name: editing.name,
              provider: editing.provider,
              model_name: editing.model_name,
              api_base_url: editing.api_base_url,
              default_max_tokens: editing.default_max_tokens || undefined,
              default_temperature: editing.default_temperature || undefined,
              default_top_p: editing.default_top_p || undefined,
              rate_limit_per_min: editing.rate_limit_per_min || undefined,
              max_tokens_per_day: editing.max_tokens_per_day || undefined,
              enabled: editing.enabled,
            }
          : { provider: 'anthropic', enabled: true }
      }
      onFinish={async (values) => {
        try {
          if (isEdit && editing) {
            const body: API.UpdateModelRequest = { ...values };
            // api_key 留空不修改；非空才覆盖
            if (!values.api_key) delete body.api_key;
            await updateModel.mutateAsync({ id: editing.id, body });
            message.success(t.model.updateSuccess);
          } else {
            await createModel.mutateAsync(values as API.CreateModelRequest);
            message.success(t.model.addSuccess);
          }
          onOpenChange(false);
          return true;
        } catch {
          return false;
        }
      }}
      submitter={{ searchConfig: { submitText: t.common.confirm } }}
    >
      <ProFormText
        name="name"
        label={t.model.name}
        rules={[{ required: true, message: `${t.model.name}不能为空` }]}
      />
      <ProFormSelect
        name="provider"
        label={t.model.provider}
        options={PROVIDER_OPTIONS}
        rules={[{ required: true, message: `请选择${t.model.provider}` }]}
        disabled={isEdit}
        tooltip={isEdit ? 'Provider 创建后不可修改' : undefined}
      />
      <ProFormText
        name="model_name"
        label={t.model.modelName}
        rules={[{ required: true, message: `${t.model.modelName}不能为空` }]}
        placeholder="claude-sonnet-4-5 / gpt-4o / qwen-max"
      />
      <ProFormText
        name="api_base_url"
        label={t.model.apiBaseURL}
        placeholder="https://api.openai.com/v1"
      />
      <ProFormText
        name="api_key"
        label={isEdit ? t.model.apiKeyReset : t.model.apiKey}
        tooltip={t.model.apiKeyTooltip}
        placeholder={t.model.apiKeyPlaceholder}
        fieldProps={{ type: 'password', autoComplete: 'new-password' }}
        rules={isEdit ? [] : [{ required: true, message: `${t.model.apiKey}不能为空` }]}
      />
      <AdvancedSection title="高级选项">
        <ProFormDigit
          name="default_max_tokens"
          label={t.model.defaultMaxTokens}
          min={1}
          fieldProps={{ precision: 0 }}
        />
        <ProFormDigit
          name="default_temperature"
          label={t.model.defaultTemperature}
          min={0}
          max={2}
          step={0.1}
        />
        <ProFormDigit
          name="default_top_p"
          label={t.model.defaultTopP}
          min={0}
          max={1}
          step={0.1}
        />
        <ProFormDigit
          name="rate_limit_per_min"
          label={t.model.rateLimitPerMin}
          tooltip={t.model.rateLimitPerMinTooltip}
          min={0}
          fieldProps={{ precision: 0 }}
        />
        <ProFormDigit
          name="max_tokens_per_day"
          label={t.model.maxTokensPerDay}
          min={0}
          fieldProps={{ precision: 0 }}
        />
        <ProFormSwitch name="enabled" label={t.model.enabled} />
      </AdvancedSection>
    </DrawerForm>
  );
}
