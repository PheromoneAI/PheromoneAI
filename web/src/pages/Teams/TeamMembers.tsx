import { PageContainer } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { App, Avatar, Button, Popconfirm, Select, Space, Tag } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { useState } from 'react';
import { useParams } from '@umijs/max';
import AddMemberModal from '@/components/team/AddMemberModal';
import RoleTag from '@/components/RoleTag';
import {
  useTeamMembers,
  useUpdateMemberRole,
  useRemoveMember,
} from '@/services/api/teamMember';
import { useTeamDetail } from '@/services/api/team';
import { t } from '@/locales/zh-CN';

/**
 * Team 成员管理（ProTable）。
 *
 * 列：avatar+display_name、role 下拉（owner 可改）、joined_at、操作（移除）。
 * 权限：owner 可改角色 + 移除；admin 可添加 + 移除（不可改角色）；member 只读。
 *
 * 可作独立路由页（/teams/:tid/members，从 useParams 读 tid），也可嵌入
 * （embedded=true 时不套 PageContainer，由父页提供 tid + 容器）。
 */
export default function TeamMembers(props: { tid?: string; embedded?: boolean }) {
  const params = useParams<{ tid: string }>();
  const tid = props.tid ?? params.tid!;
  const embedded = props.embedded ?? false;
  const { message } = App.useApp();
  const [modalOpen, setModalOpen] = useState(false);
  const { data: team } = useTeamDetail(tid);
  const { data: members, isLoading } = useTeamMembers(tid);
  const updateRole = useUpdateMemberRole(tid);
  const removeMember = useRemoveMember(tid);

  const myRole = team?.role;
  const canManage = myRole === 'owner' || myRole === 'admin';
  const canChangeRole = myRole === 'owner';

  const handleRoleChange = (uid: string, role: API.TeamRole) => {
    updateRole.mutate(
      { uid, role },
      {
        onError: (err) => {
          // last_owner 409 → 后端 message 已含说明，额外兜底
          if (err.message?.includes('last_owner')) {
            message.error(t.member.lastOwnerError);
          }
        },
      },
    );
  };

  const handleRemove = (uid: string) => {
    removeMember.mutate(uid, {
      onError: (err) => {
        if (err.message?.includes('last_owner')) {
          message.error(t.member.lastOwnerError);
        }
      },
    });
  };

  const columns: ProColumns<API.Member>[] = [
    {
      title: t.member.displayName,
      dataIndex: 'display_name',
      render: (_dom, row) => (
        <Space>
          <Avatar src={row.avatar || undefined} size="small">
            {row.display_name?.[0]?.toUpperCase()}
          </Avatar>
          <span>{row.display_name}</span>
        </Space>
      ),
    },
    {
      title: t.member.role,
      dataIndex: 'role',
      width: 160,
      render: (_dom, row) =>
        canChangeRole ? (
          <Select
            value={row.role}
            size="small"
            style={{ width: 120 }}
            onChange={(role) => handleRoleChange(row.user_id, role)}
            options={[
              { label: 'Owner', value: 'owner' },
              { label: 'Admin', value: 'admin' },
              { label: 'Member', value: 'member' },
            ]}
          />
        ) : (
          <RoleTag role={row.role} />
        ),
    },
    {
      title: t.member.joinedAt,
      dataIndex: 'joined_at',
      width: 180,
      render: (val) => (val ? new Date(val as string).toLocaleDateString() : '-'),
    },
    {
      title: t.common.operations,
      width: 100,
      render: (_dom, row) =>
        canManage ? (
          <Popconfirm
            title={t.member.removeConfirm}
            onConfirm={() => handleRemove(row.user_id)}
          >
            <Button type="link" danger size="small">
              {t.member.remove}
            </Button>
          </Popconfirm>
        ) : (
          <Tag>{t.common.empty}</Tag>
        ),
    },
  ];

  const table = (
    <ProTable<API.Member>
      rowKey="user_id"
      columns={columns}
      dataSource={members ?? []}
      loading={isLoading}
      search={false}
      pagination={false}
      size="middle"
      toolBarRender={
        canManage
          ? () => [
              <Button
                key="add"
                type="primary"
                icon={<PlusOutlined />}
                onClick={() => setModalOpen(true)}
              >
                {t.member.add}
              </Button>,
            ]
          : false
      }
    />
  );

  const content = (
    <>
      {table}
      <AddMemberModal tid={tid} open={modalOpen} onOpenChange={setModalOpen} />
    </>
  );

  if (embedded) return content;

  return (
    <PageContainer header={{ title: t.team.members, breadcrumb: {} }}>
      {content}
    </PageContainer>
  );
}
