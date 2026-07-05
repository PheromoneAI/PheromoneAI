import { App, Avatar, Button, Descriptions, Form, Input, Popconfirm, Result, Space } from 'antd';
import { useState } from 'react';
import { history, useParams } from '@umijs/max';
import { PageContainer } from '@ant-design/pro-components';
import { useTeamDetail, useUpdateTeam, useDeleteTeam } from '@/services/api/team';
import AdvancedSection from '@/components/AdvancedSection';
import AvatarUploader from '@/components/AvatarUploader';
import RoleTag from '@/components/RoleTag';
import { t } from '@/locales/zh-CN';
import { NAME_MAX_LEN } from '@/components/team/constants';

/**
 * Team 设置（/teams/:tid/settings，仅 owner）。
 *
 * 编辑 name / description / avatar；删除 Team（有 Agent 时 409 team_has_agents）。
 * 作为独立路由页套 PageContainer；tid 从 useParams 读。
 */
export default function TeamSettings(props: { tid?: string }) {
  const params = useParams<{ tid: string }>();
  const tid = props.tid ?? params.tid!;
  const { message } = App.useApp();
  const { data: team } = useTeamDetail(tid);
  const updateTeam = useUpdateTeam(tid);
  const deleteTeam = useDeleteTeam(tid);
  const [form] = Form.useForm<API.UpdateTeamRequest>();
  const [editing, setEditing] = useState(false);

  if (!team) return null;

  // 设置仅 owner 可见（spec: Team 详情独立路由页，设置页仅 owner）。
  // 非直接通过侧栏导航进入（如手输 URL）时兜底拦截，后端也会 403。
  if (team.role !== 'owner') {
    return (
      <PageContainer header={{ title: t.team.settings, breadcrumb: {} }}>
        <Result
          status="403"
          subTitle="仅 Team Owner 可访问设置页"
          extra={
            <Button type="primary" onClick={() => history.push(`/teams/${tid}/overview`)}>
              {t.team.navOverview}
            </Button>
          }
        />
      </PageContainer>
    );
  }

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

  const body = !editing ? (
    <Space orientation="vertical" style={{ width: '100%' }}>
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
  ) : (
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

  return (
    <PageContainer
      header={{
        title: `${team.name} · ${t.team.settings}`,
        breadcrumb: {},
        tags: <RoleTag role={team.role} />,
      }}
    >
      {body}
    </PageContainer>
  );
}
