import { PageContainer, ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { App, Avatar, Button, Input, Modal, Popconfirm, Space, Switch, Tag } from 'antd';
import { useState } from 'react';
import AdminTabNav from '@/components/AdminTabNav';
import {
  useAdminUsers,
  usePatchUserAdmin,
  useBanUser,
  useDeleteUser,
} from '@/services/api/admin';
import { t } from '@/locales/zh-CN';

/**
 * Admin 用户管理（/admin/users，仅 is_platform_admin）。
 *
 * ProTable：user_id / 用户名 / 显示名 / 是否 admin / 状态 / 操作。
 * 操作：授予/撤销 admin、封禁（填原因）、删除（软删）。禁止自损（后端 403 cannot_modify_self）。
 */
export default function AdminUsers() {
  const { message } = App.useApp();
  const [includeDeleted, setIncludeDeleted] = useState(false);
  const [banTarget, setBanTarget] = useState<API.AdminUser | null>(null);

  const { data, isLoading, refetch } = useAdminUsers({ include_deleted: includeDeleted });
  const patchAdmin = usePatchUserAdmin();
  const banUser = useBanUser();
  const deleteUser = useDeleteUser();

  const handleErr = (err: Error) => {
    if (err.message?.includes('cannot_modify_self')) {
      message.error(t.admin.userCannotModifySelf);
    }
  };

  const columns: ProColumns<API.AdminUser>[] = [
    {
      title: t.admin.userDisplayName,
      dataIndex: 'display_name',
      render: (_v, row) => (
        <Space>
          <Avatar src={row.avatar_url || undefined} size="small">
            {row.display_name?.[0]?.toUpperCase()}
          </Avatar>
          <span>{row.display_name}</span>
        </Space>
      ),
    },
    { title: t.admin.userUsername, dataIndex: 'username' },
    {
      title: t.admin.userUserID,
      dataIndex: 'user_id',
      copyable: true,
      width: 180,
    },
    {
      title: t.admin.userIsAdmin,
      dataIndex: 'is_platform_admin',
      width: 120,
      render: (_v, row) => (
        <Switch
          size="small"
          checked={row.is_platform_admin}
          onChange={(checked) =>
            patchAdmin.mutate(
              { uid: row.user_id, is_platform_admin: checked },
              {
                onSuccess: () =>
                  message.success(checked ? '已授予 Admin' : '已撤销 Admin'),
                onError: handleErr,
              },
            )
          }
        />
      ),
    },
    {
      title: t.admin.userStatus,
      width: 110,
      render: (_v, row) => {
        if (row.deleted) return <Tag color="default">{t.admin.userStatusDeleted}</Tag>;
        if (row.is_banned) return <Tag color="red">{t.admin.userStatusBanned}</Tag>;
        return <Tag color="green">{t.admin.userStatusNormal}</Tag>;
      },
    },
    {
      title: t.common.operations,
      width: 200,
      render: (_v, row) => (
        <Space>
          <Button
            size="small"
            danger
            disabled={row.is_banned || row.deleted}
            onClick={() => setBanTarget(row)}
          >
            {row.is_banned ? t.admin.userStatusBanned : t.admin.userBan}
          </Button>
          <Popconfirm
            title={t.admin.userDeleteConfirm}
            onConfirm={() =>
              deleteUser.mutate(
                { uid: row.user_id },
                {
                  onSuccess: () => message.success('已删除'),
                  onError: handleErr,
                },
              )
            }
          >
            <Button size="small" danger disabled={row.deleted}>
              {t.admin.userDelete}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <PageContainer header={{ title: t.admin.users, breadcrumb: {} }}>
      <AdminTabNav active="users" />
      <div style={{ marginBottom: 16 }}>
        <Space>
          <Switch
            checked={includeDeleted}
            onChange={setIncludeDeleted}
            checkedChildren={t.admin.includeDeleted}
            unCheckedChildren={t.admin.includeDeleted}
          />
          <Button onClick={() => refetch()}>{t.common.refresh}</Button>
        </Space>
      </div>
      <ProTable<API.AdminUser>
        rowKey="user_id"
        columns={columns}
        dataSource={data?.items ?? []}
        loading={isLoading}
        search={false}
        pagination={{ pageSize: 20 }}
        size="middle"
        options={false}
      />
      <BanModal
        target={banTarget}
        onOpenChange={(o) => !o && setBanTarget(null)}
        onSubmit={async (reason) => {
          if (!banTarget) return;
          await banUser.mutateAsync(
            { uid: banTarget.user_id, reason },
            { onError: handleErr },
          );
          message.success('已封禁');
        }}
      />
    </PageContainer>
  );
}

/** 封禁弹窗（填原因） */
function BanModal(props: {
  target: API.AdminUser | null;
  onOpenChange: (o: boolean) => void;
  onSubmit: (reason: string) => Promise<void>;
}) {
  const [reason, setReason] = useState('');
  return (
    <Modal
      title={t.admin.userBan}
      open={!!props.target}
      onCancel={() => props.onOpenChange(false)}
      onOk={async () => {
        await props.onSubmit(reason.trim());
        setReason('');
        props.onOpenChange(false);
      }}
      destroyOnHidden
    >
      <p style={{ color: '#909399' }}>{t.admin.userBanConfirm}</p>
      <Input.TextArea
        value={reason}
        onChange={(e) => setReason(e.target.value)}
        placeholder={t.admin.userBanReasonPlaceholder}
        autoSize={{ minRows: 2 }}
      />
    </Modal>
  );
}
