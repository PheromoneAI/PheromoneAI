import {
  ModalForm,
  ProFormSelect,
  ProFormText,
} from '@ant-design/pro-components';
import { App } from 'antd';
import { useAddMember } from '@/services/api/teamMember';
import { t } from '@/locales/zh-CN';

interface AddMemberModalProps {
  tid: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/**
 * 添加成员弹窗。
 *
 * 字段：user_id（输入框）+ role 下拉（owner 不可选——只有平台 Admin 指派端点可设 owner）。
 * 提示「user_id 形如 u_xxxx，从用户登录信息获取」（v0.2 改搜索框）。
 */
export default function AddMemberModal({
  tid,
  open,
  onOpenChange,
}: AddMemberModalProps) {
  const addMember = useAddMember(tid);
  const { message } = App.useApp();

  return (
    <ModalForm<API.AddMemberRequest>
      title={t.member.add}
      open={open}
      onOpenChange={onOpenChange}
      modalProps={{ destroyOnHidden: true, mask: { closable: false } }}
      onFinish={async (values) => {
        try {
          await addMember.mutateAsync(values);
          message.success(t.member.addSuccess);
          onOpenChange(false);
          return true;
        } catch {
          return false;
        }
      }}
      submitter={{ searchConfig: { submitText: t.common.confirm } }}
    >
      <ProFormText
        name="user_id"
        label={t.member.userId}
        placeholder={t.member.userIdPlaceholder}
        tooltip={t.member.userIdTooltip}
        rules={[{ required: true, message: `${t.member.userId}不能为空` }]}
      />
      <ProFormSelect
        name="role"
        label={t.member.role}
        rules={[{ required: true, message: `请选择${t.member.role}` }]}
        options={[
          { label: 'Admin', value: 'admin' },
          { label: 'Member', value: 'member' },
        ]}
        initialValue="member"
      />
    </ModalForm>
  );
}
