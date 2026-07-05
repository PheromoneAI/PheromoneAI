import {
  ModalForm,
  ProForm,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { App, Form } from 'antd';
import { useCreateTeam } from '@/services/api/team';
import AdvancedSection from '@/components/AdvancedSection';
import AvatarUploader from '@/components/AvatarUploader';
import { t } from '@/locales/zh-CN';
import { NAME_MAX_LEN } from './constants';

interface CreateTeamModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** 创建成功回调，参数为新 Team */
  onSuccess?: (team: API.Team) => void;
}

/** 从 mutateAsync 抛出的错误里取后端 error code。
 *  umi request 的 errorThrower 挂 err.data；axios 原始错误挂 err.response.data。
 *  两种结构都兼容。 */
function errorCode(err: unknown): string | undefined {
  const e = err as { data?: API.ErrorResponse; response?: { data?: API.ErrorResponse } };
  return e?.data?.error ?? e?.response?.data?.error;
}

/**
 * 创建 Team 弹窗（ModalForm）。
 *
 * 字段：name（必填，max 128）/ description（可选）/ avatar URL（可选）。
 * 提交调 useCreateTeam；成功后 message.success + 关闭 + onSuccess 回调。
 * 重名（409 team_name_taken）回填 name 字段错误，不弹 toast。
 */
export default function CreateTeamModal({
  open,
  onOpenChange,
  onSuccess,
}: CreateTeamModalProps) {
  const createTeam = useCreateTeam();
  const { message } = App.useApp();
  const [form] = Form.useForm<API.CreateTeamRequest>();

  return (
    <ModalForm<API.CreateTeamRequest>
      form={form}
      title={t.team.create}
      open={open}
      onOpenChange={onOpenChange}
      modalProps={{ destroyOnHidden: true, mask: { closable: false } }}
      onFinish={async (values) => {
        try {
          const team = await createTeam.mutateAsync(values);
          message.success(t.team.createSuccess);
          onOpenChange(false);
          onSuccess?.(team);
          return true;
        } catch (err) {
          if (errorCode(err) === 'team_name_taken') {
            form.setFields([
              { name: 'name', errors: ['该名称已被占用，请换一个'] },
            ]);
          }
          // 其他错误由 React Query 全局 mutation onError 提示
          return false;
        }
      }}
      submitter={{ searchConfig: { submitText: t.common.confirm } }}
    >
      <ProFormText
        name="name"
        label={t.team.name}
        placeholder={t.team.name}
        tooltip={t.team.nameTooltip}
        validateFirst
        rules={[
          { required: true, message: `${t.team.name}不能为空` },
          { max: NAME_MAX_LEN, message: `不超过 ${NAME_MAX_LEN} 个字符` },
        ]}
        fieldProps={{ maxLength: NAME_MAX_LEN }}
      />
      <AdvancedSection title="高级选项">
        <ProFormTextArea
          name="description"
          label={t.team.description}
          placeholder={t.team.descriptionPlaceholder}
          fieldProps={{ maxLength: 280, showCount: true, autoSize: { minRows: 2 } }}
        />
        <ProForm.Item name="avatar" label={t.team.avatar}>
          <AvatarUploader shape="circle" />
        </ProForm.Item>
      </AdvancedSection>
    </ModalForm>
  );
}
