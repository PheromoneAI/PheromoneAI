import {
  ModalForm,
  ProFormText,
  ProFormTextArea,
} from '@ant-design/pro-components';
import { App } from 'antd';
import { useCreateTeam } from '@/services/api/team';
import { t } from '@/locales/zh-CN';
import { NAME_MAX_LEN } from './constants';

interface CreateTeamModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** 创建成功回调，参数为新 Team */
  onSuccess?: (team: API.Team) => void;
}

/**
 * 创建 Team 弹窗（ModalForm）。
 *
 * 字段：name（必填，max 128）/ description（可选）/ avatar URL（可选）。
 * 提交调 useCreateTeam；成功后 message.success + 关闭 + onSuccess 回调。
 */
export default function CreateTeamModal({
  open,
  onOpenChange,
  onSuccess,
}: CreateTeamModalProps) {
  const createTeam = useCreateTeam();
  const { message } = App.useApp();

  return (
    <ModalForm<API.CreateTeamRequest>
      title={t.team.create}
      open={open}
      onOpenChange={onOpenChange}
      modalProps={{ destroyOnClose: true, maskClosable: false }}
      onFinish={async (values) => {
        try {
          const team = await createTeam.mutateAsync(values);
          message.success(t.team.createSuccess);
          onOpenChange(false);
          onSuccess?.(team);
          return true;
        } catch {
          // errorHandler 已弹 message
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
      <ProFormTextArea
        name="description"
        label={t.team.description}
        placeholder={t.team.descriptionPlaceholder}
        fieldProps={{ maxLength: 280, showCount: true, autoSize: { minRows: 2 } }}
      />
      <ProFormText
        name="avatar"
        label={t.team.avatar}
        placeholder="https://..."
        rules={[{ type: 'url', message: '请输入合法的 http(s) URL' }]}
      />
    </ModalForm>
  );
}
