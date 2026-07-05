import { PageContainer, ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { App, Button, Input, Modal, Popconfirm, Space, Tabs, Tag } from 'antd';
import { useState } from 'react';
import AdminTabNav from '@/components/AdminTabNav';
import ReviewStatusTag from '@/components/ReviewStatusTag';
import {
  useAdminSkills,
  useReviewSkill,
  useSetSkillVisibility,
  useAdminDeleteSkill,
} from '@/services/api/admin';
import { t } from '@/locales/zh-CN';

/**
 * Admin Skill 审核（/admin/skills，仅 is_platform_admin）。
 *
 * 两个 tab：待审核（pending）/ 全部。操作：通过/驳回（填原因）、下架/上架、强制删除。
 * 审核非 pending → 后端 409 invalid_state。
 */
export default function AdminSkills() {
  const { message } = App.useApp();
  const [tab, setTab] = useState('pending');
  const [rejectTarget, setRejectTarget] = useState<API.Skill | null>(null);

  const { data, isLoading, refetch } = useAdminSkills();
  const reviewSkill = useReviewSkill();
  const setVisibility = useSetSkillVisibility();
  const deleteSkill = useAdminDeleteSkill();

  const all = data ?? [];
  const list = tab === 'pending' ? all.filter((s) => s.status === 'pending') : all;

  const handleApprove = (s: API.Skill) => {
    reviewSkill.mutate(
      { sid: s.skill_id, body: { action: 'approve' } },
      {
        onSuccess: () => message.success(t.admin.approve),
        onError: (err) => {
          if (err.message?.includes('invalid_state')) {
            message.error('该 Skill 不在待审核状态');
          }
        },
      },
    );
  };

  const columns: ProColumns<API.Skill>[] = [
    { title: t.hub.skillName, dataIndex: 'name' },
    { title: t.hub.skillVersion, dataIndex: 'version', width: 90 },
    {
      title: '来源',
      dataIndex: 'source',
      width: 100,
      render: (v) => <Tag>{v as string}</Tag>,
    },
    {
      title: '状态',
      width: 110,
      render: (_v, row) => <ReviewStatusTag status={row.status} enabled={row.enabled} />,
    },
    {
      title: t.common.operations,
      width: 280,
      render: (_v, row) => (
        <Space>
          {row.status === 'pending' ? (
            <>
              <Button size="small" type="primary" onClick={() => handleApprove(row)}>
                {t.admin.approve}
              </Button>
              <Button size="small" danger onClick={() => setRejectTarget(row)}>
                {t.admin.reject}
              </Button>
            </>
          ) : null}
          {row.status === 'published' ? (
            <Button
              size="small"
              onClick={() =>
                setVisibility.mutate(
                  { sid: row.skill_id, enabled: !row.enabled },
                  { onSuccess: () => message.success('已更新') },
                )
              }
            >
              {row.enabled ? t.admin.putOffline : t.admin.putOnline}
            </Button>
          ) : null}
          <Popconfirm
            title={t.admin.forceDeleteConfirm}
            onConfirm={() =>
              deleteSkill.mutate(
                { sid: row.skill_id },
                { onSuccess: () => message.success(t.hub.deleteSuccess) },
              )
            }
          >
            <Button size="small" danger>
              {t.admin.forceDelete}
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <PageContainer header={{ title: t.admin.skills, breadcrumb: {} }}>
      <AdminTabNav active="skills" />
      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          { key: 'pending', label: t.admin.statusPending },
          { key: 'all', label: '全部' },
        ]}
        style={{ marginBottom: 16 }}
      />
      <ProTable<API.Skill>
        rowKey="skill_id"
        columns={columns}
        dataSource={list}
        loading={isLoading}
        search={false}
        pagination={{ pageSize: 20 }}
        size="middle"
        options={{ reload: () => refetch() }}
      />
      <RejectModal
        target={rejectTarget}
        onOpenChange={(o) => !o && setRejectTarget(null)}
        onSubmit={async (reason) => {
          if (!rejectTarget) return;
          await reviewSkill.mutateAsync({
            sid: rejectTarget.skill_id,
            body: { action: 'reject', reason },
          });
          message.success(t.admin.reject);
        }}
      />
    </PageContainer>
  );
}

/** 驳回原因弹窗（skill/mcp 共用形态） */
function RejectModal(props: {
  target: API.Skill | null;
  onOpenChange: (o: boolean) => void;
  onSubmit: (reason: string) => Promise<void>;
}) {
  const [reason, setReason] = useState('');
  return (
    <Modal
      title={t.admin.reject}
      open={!!props.target}
      onCancel={() => props.onOpenChange(false)}
      onOk={async () => {
        await props.onSubmit(reason.trim());
        setReason('');
        props.onOpenChange(false);
      }}
      destroyOnHidden
    >
      <Input.TextArea
        value={reason}
        onChange={(e) => setReason(e.target.value)}
        placeholder={t.admin.rejectReasonPlaceholder}
        autoSize={{ minRows: 2 }}
      />
    </Modal>
  );
}
