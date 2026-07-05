import { PageContainer } from '@ant-design/pro-components';
import {
  App,
  Button,
  Card,
  Empty,
  Input,
  Modal,
  Skeleton,
  Space,
  Tabs,
  Tag,
  Typography,
  Upload,
} from 'antd';
import type { UploadProps } from 'antd';
import {
  PlusOutlined,
  ThunderboltOutlined,
  EditOutlined,
  DeleteOutlined,
  InboxOutlined,
} from '@ant-design/icons';
import { useEffect, useState } from 'react';
import {
  useSkillList,
  useCreateSkill,
  useDeleteSkill,
  useUpdateSkill,
} from '@/services/api/skill';
import ReviewStatusTag from '@/components/ReviewStatusTag';
import { t } from '@/locales/zh-CN';

/**
 * Skill Hub（/skills）。
 *
 * 两个 tab：
 * - 已发布：GET /api/skills（默认 published AND enabled），全员可浏览
 * - 我上传的：GET /api/skills?scope=mine，本人全状态（pending 可编辑/删除，published 只读）
 *
 * 上传弹窗：SKILL.md 文件 + name/description/version → POST /api/skills → 待审核。
 */

const { Dragger } = Upload;

export default function Skills() {
  const { message } = App.useApp();
  const [tab, setTab] = useState('published');
  const [uploadOpen, setUploadOpen] = useState(false);
  const [editTarget, setEditTarget] = useState<API.Skill | null>(null);

  const publishedQ = useSkillList();
  const mineQ = useSkillList({ scope: 'mine' });
  const createSkill = useCreateSkill();
  const deleteSkill = useDeleteSkill();
  const updateSkill = useUpdateSkill();

  const isLoading = tab === 'published' ? publishedQ.isLoading : mineQ.isLoading;
  const list = tab === 'published' ? publishedQ.data ?? [] : mineQ.data ?? [];
  const mine = tab === 'mine';

  const handleDelete = (s: API.Skill) => {
    deleteSkill.mutate(
      { sid: s.skill_id, force: false },
      {
        onSuccess: () => message.success(t.hub.deleteSuccess),
        onError: (err) => {
          if (err.message?.includes('resource_in_use')) {
            message.error('该 Skill 被 Agent 引用，无法删除');
          }
        },
      },
    );
  };

  const renderCard = (s: API.Skill) => {
    const canEdit = mine && s.status === 'pending';
    return (
      <Card
        key={s.skill_id}
        hoverable
        size="small"
        title={
          <Space>
            <ThunderboltOutlined style={{ color: '#1677FF' }} />
            <Typography.Text strong>{s.name}</Typography.Text>
            <Tag>{s.version}</Tag>
          </Space>
        }
        extra={
          mine ? (
            <ReviewStatusTag status={s.status} />
          ) : (
            <Tag color="blue">{s.source}</Tag>
          )
        }
      >
        <Typography.Paragraph
          type="secondary"
          ellipsis={{ rows: 3 }}
          style={{ marginBottom: 8 }}
        >
          {s.description || '—'}
        </Typography.Paragraph>
        {mine && s.status === 'rejected' && s.reject_reason ? (
          <Typography.Text type="danger" style={{ fontSize: 12 }}>
            驳回原因：{s.reject_reason}
          </Typography.Text>
        ) : null}
        {canEdit ? (
          <Space style={{ marginTop: 8 }}>
            <Button
              size="small"
              icon={<EditOutlined />}
              onClick={() => setEditTarget(s)}
            >
              {t.common.edit}
            </Button>
            <Button
              size="small"
              danger
              icon={<DeleteOutlined />}
              onClick={() => handleDelete(s)}
            >
              删除
            </Button>
          </Space>
        ) : null}
      </Card>
    );
  };

  return (
    <PageContainer
      header={{ title: t.hub.skillsTitle, breadcrumb: {} }}
      extra={[
        <Button
          key="upload"
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => setUploadOpen(true)}
        >
          {t.hub.upload}
        </Button>,
      ]}
    >
      <p style={{ color: '#909399', marginTop: -8, marginBottom: 16 }}>
        {t.hub.skillsSubtitle}
      </p>

      <Tabs
        activeKey={tab}
        onChange={setTab}
        items={[
          { key: 'published', label: t.hub.tabPublished },
          { key: 'mine', label: t.hub.tabMine },
        ]}
      />

      {isLoading ? (
        <Skeleton active paragraph={{ rows: 4 }} />
      ) : list.length === 0 ? (
        <Empty description={mine ? t.hub.mineEmpty : t.common.empty} />
      ) : (
        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(300px, 1fr))',
            gap: 16,
          }}
        >
          {list.map((s) => renderCard(s))}
        </div>
      )}

      <SkillUploadModal
        open={uploadOpen}
        onOpenChange={setUploadOpen}
        loading={createSkill.isPending}
        submit={createSkill.mutateAsync}
      />

      <SkillEditModal
        target={editTarget}
        loading={updateSkill.isPending}
        onOpenChange={(o) => !o && setEditTarget(null)}
        submit={updateSkill.mutateAsync}
      />
    </PageContainer>
  );
}

/** Skill 上传弹窗 */
function SkillUploadModal(props: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  loading: boolean;
  submit: (args: {
    skill_md: File;
    name: string;
    description?: string;
    version?: string;
  }) => Promise<unknown>;
}) {
  const { message } = App.useApp();
  const [file, setFile] = useState<File | null>(null);
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [version, setVersion] = useState('1.0.0');

  const reset = () => {
    setFile(null);
    setName('');
    setDescription('');
    setVersion('1.0.0');
  };

  const draggerProps: UploadProps = {
    beforeUpload: (f) => {
      setFile(f);
      return false;
    },
    onRemove: () => setFile(null),
    fileList: file ? ([{ uid: '-1', name: file.name }] as never) : [],
    maxCount: 1,
  };

  const handleOk = async () => {
    if (!file) {
      message.error('请选择 SKILL.md 文件');
      return;
    }
    if (!name.trim()) {
      message.error('请填写名称');
      return;
    }
    try {
      await props.submit({
        skill_md: file,
        name: name.trim(),
        description: description.trim() || undefined,
        version: version.trim() || undefined,
      });
      message.success(t.hub.uploadSuccess);
      reset();
      props.onOpenChange(false);
    } catch {
      // onError 已全局提示
    }
  };

  return (
    <Modal
      title={t.hub.uploadSkill}
      open={props.open}
      onCancel={() => props.onOpenChange(false)}
      onOk={handleOk}
      confirmLoading={props.loading}
      destroyOnHidden
    >
      <Space orientation="vertical" style={{ width: '100%' }} size="middle">
        <div>
          <Typography.Text strong>{t.hub.skillMd}</Typography.Text>
          <Typography.Text type="secondary" style={{ display: 'block', fontSize: 12 }}>
            {t.hub.skillMdHint}
          </Typography.Text>
          <Dragger {...draggerProps}>
            <p className="ant-upload-drag-icon">
              <InboxOutlined />
            </p>
            <p className="ant-upload-text">点击或拖拽 SKILL.md 到此</p>
          </Dragger>
        </div>
        <Field label={t.hub.skillName}>
          <Input value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={t.hub.skillDescription}>
          <Input value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <Field label={t.hub.skillVersion}>
          <Input
            value={version}
            placeholder={t.hub.versionPlaceholder}
            onChange={(e) => setVersion(e.target.value)}
          />
        </Field>
      </Space>
    </Modal>
  );
}

/** Skill 编辑弹窗（pending 态改 description/version/重新上传文件） */
function SkillEditModal(props: {
  target: API.Skill | null;
  loading: boolean;
  onOpenChange: (o: boolean) => void;
  submit: (args: {
    sid: string;
    skill_md?: File;
    description?: string;
    version?: string;
  }) => Promise<unknown>;
}) {
  const { message } = App.useApp();
  const [file, setFile] = useState<File | null>(null);
  const [description, setDescription] = useState('');
  const [version, setVersion] = useState('');

  const target = props.target;
  const open = !!target;

  // 打开时用目标值填充（留空 = 不改）
  useEffect(() => {
    if (target) {
      setFile(null);
      setDescription('');
      setVersion('');
    }
  }, [target]);

  const handleOk = async () => {
    if (!target) return;
    try {
      await props.submit({
        sid: target.skill_id,
        skill_md: file ?? undefined,
        description: description.trim() || undefined,
        version: version.trim() || undefined,
      });
      message.success(t.hub.editSuccess);
      props.onOpenChange(false);
    } catch {
      // onError 全局提示
    }
  };

  const draggerProps: UploadProps = {
    beforeUpload: (f) => {
      setFile(f);
      return false;
    },
    onRemove: () => setFile(null),
    fileList: file ? ([{ uid: '-1', name: file.name }] as never) : [],
    maxCount: 1,
  };

  return (
    <Modal
      title={t.common.edit}
      open={open}
      onCancel={() => props.onOpenChange(false)}
      onOk={handleOk}
      confirmLoading={props.loading}
      destroyOnHidden
    >
      <Space orientation="vertical" style={{ width: '100%' }} size="middle">
        <Typography.Text type="secondary">
          编辑「{target?.name}」— 留空表示不修改。
        </Typography.Text>
        <div>
          <Typography.Text strong>{t.hub.skillMd}（可选）</Typography.Text>
          <Dragger {...draggerProps}>
            <p className="ant-upload-drag-icon">
              <InboxOutlined />
            </p>
            <p className="ant-upload-text">重新上传 SKILL.md（可选）</p>
          </Dragger>
        </div>
        <Field label={t.hub.skillDescription}>
          <Input
            placeholder={target?.description}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field label={t.hub.skillVersion}>
          <Input
            placeholder={target?.version}
            value={version}
            onChange={(e) => setVersion(e.target.value)}
          />
        </Field>
      </Space>
    </Modal>
  );
}

/** 带 label 的字段容器 */
function Field(props: { label: string; children: React.ReactNode }) {
  return (
    <div>
      <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
        {props.label}
      </Typography.Text>
      {props.children}
    </div>
  );
}
