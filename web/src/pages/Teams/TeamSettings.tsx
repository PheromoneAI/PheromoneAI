import { App, Avatar, Button, Descriptions, Form, Input, Popconfirm, Space } from 'antd';
import { useState } from 'react';
import { history } from '@umijs/max';
import { useTeamDetail, useUpdateTeam, useDeleteTeam } from '@/services/api/team';
import AdvancedSection from '@/components/AdvancedSection';
import AvatarUploader from '@/components/AvatarUploader';
import { t } from '@/locales/zh-CN';
import { NAME_MAX_LEN } from '@/components/team/constants';

/**
 * Team 设置（仅 owner 可见）。
 *
 * 编辑 name / description / avatar；删除 Team（有 Agent 时 409 team_has_agents）。
 */
export default function TeamSettings({ tid }: { tid: string }) {
  const { message } = App.useApp();
  const { data: team } = useTeamDetail(tid);
  const updateTeam = useUpdateTeam(tid);
  const deleteTeam = useDeleteTeam(tid);
  const [form] = Form.useForm<API.UpdateTeamRequest>();
  const [editing, setEditing] = useState(false);

  if (!team) return null;

  const handleSave = async () => {
    const values = await form.validateFields();
    updateTeam.mutate(values, {
      onSuccess: () => {
        message.success(t.common.save + '成功');
        setEditing(false);
      },
    });
  };

  const handleDelete = () => {
    deleteTeam.mutate(undefined, {
      onSuccess: () => {
        message.success(t.team.deleteSuccess);
        history.replace('/teams');
      },
      onError: (err) => {
        const e = err as { data?: API.ErrorResponse; response?: { data?: API.ErrorResponse } };
        const code = e?.data?.error ?? e?.response?.data?.error;
        if (code === 'team_has_agents') {
          message.error('Team 下仍有 Agent，请先迁移或删除');
        }
      },
    });
  };

  if (!editing) {
    return (
      <Space direction="vertical" style={{ width: '100%' }}>
        <Descriptions column={1} bordered size="small">
          <Descriptions.Item label={t.team.name}>{team.name}</Descriptions.Item>
          <Descriptions.Item label={t.team.description}>
            {team.description || '—'}
          </Descriptions.Item>
          <Descriptions.Item label={t.team.avatar}>
            {team.avatar ? <Avatar src={team.avatar} size={48} /> : '—'}
          </Descriptions.Item>
        </Descriptions>
        <Button onClick={() => setEditing(true)}>{t.common.edit}</Button>
        <Popconfirm title={t.team.deleteConfirm} onConfirm={handleDelete}>
          <Button danger>{t.team.delete}</Button>
        </Popconfirm>
      </Space>
    );
  }

  return (
    <Form<API.UpdateTeamRequest>
      form={form}
      layout="vertical"
      initialValues={{
        name: team.name,
        description: team.description,
        avatar: team.avatar,
      }}
    >
      <Form.Item
        name="name"
        label={t.team.name}
        rules={[{ required: true }, { max: NAME_MAX_LEN }]}
      >
        <Input maxLength={NAME_MAX_LEN} />
      </Form.Item>
      <AdvancedSection title="高级选项">
        <Form.Item name="description" label={t.team.description}>
          <Input.TextArea autoSize={{ minRows: 2 }} />
        </Form.Item>
        <Form.Item name="avatar" label={t.team.avatar}>
          <AvatarUploader shape="circle" />
        </Form.Item>
      </AdvancedSection>
      <Space>
        <Button type="primary" loading={updateTeam.isPending} onClick={handleSave}>
          {t.common.save}
        </Button>
        <Button onClick={() => setEditing(false)}>{t.common.cancel}</Button>
      </Space>
    </Form>
  );
}
