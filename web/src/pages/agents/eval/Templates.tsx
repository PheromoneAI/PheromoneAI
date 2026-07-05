import { Button, Card, Col, Empty, Input, Modal, Row, Spin, Tag, Typography } from 'antd';
import { ArrowLeftOutlined, SearchOutlined } from '@ant-design/icons';
import { history, useParams } from '@umijs/max';
import { useState } from 'react';
import type { FC } from 'react';
import PageContainer from '@/components/PageContainer';
import { t } from '@/locales/zh-CN';
import { useEvalTemplates, useEvalTemplateUse } from '@/services/api/evalTemplate';

const SOURCE_TABS: { key: string; label: string }[] = [
  { key: 'builtin', label: t.eval.builtin },
  { key: 'organization', label: t.eval.organization },
  { key: 'mine', label: t.eval.mine },
];

const Templates: FC = () => {
  const { name, tid } = useParams<{ name: string; tid: string }>();
  const [activeTab, setActiveTab] = useState('builtin');
  const [keyword, setKeyword] = useState('');
  const tplQ = useEvalTemplates();
  const useMut = useEvalTemplateUse();

  const [useModal, setUseModal] = useState<API.EvalTemplate | null>(null);
  const [newName, setNewName] = useState('');

  const filtered = (tplQ.data ?? []).filter((tpl) => {
    const src = tpl.source || 'builtin';
    const tabOk = activeTab === 'mine' ? true : src === activeTab || (activeTab === 'builtin' && src === 'builtin');
    if (!tabOk && activeTab !== 'mine') return false;
    if (activeTab === 'mine' && src !== 'user') return false;
    if (!keyword) return true;
    const kw = keyword.toLowerCase();
    return (
      tpl.name.toLowerCase().includes(kw) ||
      tpl.description.toLowerCase().includes(kw)
    );
  });

  const handleUse = async () => {
    if (!useModal) return;
    const created = await useMut.mutateAsync({
      tid: useModal.template_id,
      name: newName || useModal.name,
    });
    setUseModal(null);
    setNewName('');
    history.push(`/teams/${tid}/agents/${name}/eval/scenarios/${created.scenario_id}`);
  };

  return (
    <PageContainer
      title={t.eval.templateMarket}
      breadcrumb={{
        items: [
          { title: t.common.back, path: `/teams/${tid}/agents/${name}/eval/scenarios` },
          { title: t.eval.templates },
        ],
      }}
    >
      <Button
        icon={<ArrowLeftOutlined />}
        style={{ marginBottom: 16 }}
        onClick={() => history.push(`/teams/${tid}/agents/${name}/eval/scenarios`)}
      >
        {t.common.back}
      </Button>

      <Row gutter={12} style={{ marginBottom: 16 }}>
        {SOURCE_TABS.map((tab) => (
          <Col key={tab.key}>
            <Button
              type={activeTab === tab.key ? 'primary' : 'default'}
              onClick={() => setActiveTab(tab.key)}
            >
              {tab.label}
            </Button>
          </Col>
        ))}
        <Col flex="auto">
          <Input
            prefix={<SearchOutlined />}
            placeholder={t.eval.searchPlaceholder}
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
            allowClear
          />
        </Col>
      </Row>

      {tplQ.isLoading ? <Spin /> : null}

      {filtered.length === 0 ? (
        <Empty description={t.common.empty} />
      ) : (
        <Row gutter={[16, 16]}>
          {filtered.map((tpl) => (
            <Col key={tpl.template_id} span={8}>
              <Card
                size="small"
                title={
                  <span>
                    {tpl.name}{' '}
                    <Tag>{tpl.category}</Tag>
                  </span>
                }
              >
                <Typography.Paragraph ellipsis={{ rows: 3 }} style={{ marginBottom: 12, minHeight: 60 }}>
                  {tpl.description}
                </Typography.Paragraph>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {tpl.source} · {tpl.usage_count} 次使用
                </Typography.Text>
                <div style={{ marginTop: 12, textAlign: 'right' }}>
                  <Button
                    type="primary"
                    size="small"
                    onClick={() => {
                      setUseModal(tpl);
                      setNewName(tpl.name);
                    }}
                  >
                    {t.eval.useTemplate}
                  </Button>
                </div>
              </Card>
            </Col>
          ))}
        </Row>
      )}

      <Modal
        title={t.eval.useTemplate}
        open={!!useModal}
        onCancel={() => setUseModal(null)}
        onOk={handleUse}
        confirmLoading={useMut.isPending}
        okText={t.common.confirm}
        cancelText={t.common.cancel}
      >
        <div style={{ marginBottom: 8 }}>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{t.eval.targetAgent}</div>
          <Input value={name} disabled />
        </div>
        <div>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{t.eval.newScenarioName}</div>
          <Input value={newName} onChange={(e) => setNewName(e.target.value)} />
        </div>
      </Modal>
    </PageContainer>
  );
};

export default Templates;
