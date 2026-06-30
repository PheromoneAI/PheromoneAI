import { PageContainer } from '@ant-design/pro-components';
import { ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { App, Button, Popconfirm, Space, Tag } from 'antd';
import { PlusOutlined, EditOutlined } from '@ant-design/icons';
import { useState } from 'react';
import { useParams } from '@umijs/max';
import AddModelForm from '@/components/team/AddModelForm';
import {
  useTeamModels,
  useDeleteModel,
} from '@/services/api/teamModel';
import { useTeamDetail } from '@/services/api/team';
import { t } from '@/locales/zh-CN';

/**
 * Team 模型管理（ProTable）。
 *
 * 列：name / provider / model_name / api_key_preview（仅 prefix）/ 状态 / 操作。
 * 添加/编辑走 AddModelForm（Drawer）。删除被 Agent 引用时后端 409 model_in_use。
 *
 * 可作独立路由页（/teams/:tid/models，从 useParams 读 tid），也可嵌入
 * （embedded=true 时不套 PageContainer）。
 */
export default function TeamModels(props: { tid?: string; embedded?: boolean }) {
  const params = useParams<{ tid: string }>();
  const tid = props.tid ?? params.tid!;
  const embedded = props.embedded ?? false;
  const { message } = App.useApp();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editing, setEditing] = useState<API.TeamModel | undefined>(undefined);

  const { data: team } = useTeamDetail(tid);
  const { data: models, isLoading } = useTeamModels(tid);
  const deleteModel = useDeleteModel(tid);

  const canManage = team?.role === 'owner' || team?.role === 'admin';

  const openCreate = () => {
    setEditing(undefined);
    setDrawerOpen(true);
  };
  const openEdit = (m: API.TeamModel) => {
    setEditing(m);
    setDrawerOpen(true);
  };

  const handleDelete = (m: API.TeamModel) => {
    deleteModel.mutate(m.id, {
      onError: (err) => {
        if (err.message?.includes('model_in_use')) {
          message.error(t.model.inUseError);
        }
      },
    });
  };

  const columns: ProColumns<API.TeamModel>[] = [
    { title: t.model.name, dataIndex: 'name' },
    { title: t.model.provider, dataIndex: 'provider', width: 110 },
    { title: t.model.modelName, dataIndex: 'model_name' },
    {
      title: t.model.apiKeyPreview,
      dataIndex: 'api_key_preview',
      width: 140,
      render: (val) => (
        <code style={{ color: '#909399' }}>{val || '—'}</code>
      ),
    },
    {
      title: t.model.status,
      dataIndex: 'enabled',
      width: 90,
      render: (_, row) =>
        row.enabled ? <Tag color="green">启用</Tag> : <Tag>停用</Tag>,
    },
    {
      title: t.common.operations,
      width: 140,
      render: (_dom, row) =>
        canManage ? (
          <Space>
            <Button
              type="link"
              size="small"
              icon={<EditOutlined />}
              onClick={() => openEdit(row)}
            >
              {t.common.edit}
            </Button>
            <Popconfirm
              title={t.model.deleteConfirm}
              onConfirm={() => handleDelete(row)}
            >
              <Button type="link" danger size="small">
                {t.model.delete}
              </Button>
            </Popconfirm>
          </Space>
        ) : (
          <Tag>{t.common.empty}</Tag>
        ),
    },
  ];

  const table = (
    <ProTable<API.TeamModel>
      rowKey="id"
      columns={columns}
      dataSource={models ?? []}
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
                onClick={openCreate}
              >
                {t.model.add}
              </Button>,
            ]
          : false
      }
    />
  );

  const content = (
    <>
      {table}
      <AddModelForm
        tid={tid}
        open={drawerOpen}
        onOpenChange={setDrawerOpen}
        editing={editing}
      />
    </>
  );

  if (embedded) return content;

  return (
    <PageContainer header={{ title: t.team.models, breadcrumb: {} }}>
      {content}
    </PageContainer>
  );
}
