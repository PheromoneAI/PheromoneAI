import {
  Alert,
  Button,
  Col,
  Dropdown,
  Modal,
  Progress,
  Row,
  Spin,
  Statistic,
  Switch,
  Typography,
} from 'antd';
import {
  DownloadOutlined,
  ShareAltOutlined,
} from '@ant-design/icons';
import type { MenuProps } from 'antd';
import { useParams } from '@umijs/max';
import { useMemo, useState } from 'react';
import type { FC } from 'react';
import PageContainer from '@/components/PageContainer';
import RunProgressTimeline from '@/components/eval/RunProgressTimeline';
import ToolCallChart from '@/components/eval/ToolCallChart';
import TokenDistribution from '@/components/eval/TokenDistribution';
import JudgeScoreBar from '@/components/eval/JudgeScoreBar';
import { useEvalRun, useCancelEvalRun, useCreateEvalShare, downloadEvalArtifact } from '@/services/api/evalRun';
import { useEvalProgress } from '@/hooks/useEvalProgress';
import {
  EVAL_RUN_STATUS_LABEL,
  CHART_COLORS,
} from '@/components/eval/constants';
import { t } from '@/locales/zh-CN';

const RunDetail: FC = () => {
  const { name, rid, tid } = useParams<{ name: string; rid: string; tid: string }>();
  const runQ = useEvalRun(name, rid);
  const cancelMut = useCancelEvalRun(name!, rid);
  const shareMut = useCreateEvalShare(name!, rid);

  const run = runQ.data?.run;
  const results = runQ.data?.results ?? [];
  const isLive = run?.status === 'pending' || run?.status === 'running';

  // 实时进度（仅运行中订阅）
  const sseUrl = isLive ? `/api/agents/${name}/eval/runs/${rid}/events` : null;
  const progress = useEvalProgress(sseUrl, {
    enabled: isLive,
    totalTestCases: run?.total_test_cases,
  });

  // 图表数据聚合
  const toolData = useMemo(() => {
    const counts = new Map<string, number>();
    for (const r of results) {
      for (const s of r.steps) {
        for (const tc of s.tool_calls) {
          counts.set(tc.name, (counts.get(tc.name) ?? 0) + 1);
        }
      }
    }
    return [...counts.entries()].map(([name, count]) => ({ name, count }));
  }, [results]);

  const tokenData = useMemo(
    () =>
      results.flatMap((r, i) =>
        r.steps.map((s) => ({ test_case: `#${i + 1}`, tokens: s.total_tokens })),
      ),
    [results],
  );

  const judgeData = useMemo(() => {
    const acc = new Map<string, { sum: number; n: number }>();
    for (const r of results) {
      for (const s of r.steps) {
        for (const [k, v] of Object.entries(s.llm_judge_scores)) {
          const e = acc.get(k) ?? { sum: 0, n: 0 };
          e.sum += v;
          e.n += 1;
          acc.set(k, e);
        }
      }
    }
    return [...acc.entries()].map(([criteria, e]) => ({
      criteria,
      score: e.n ? e.sum / e.n : 0,
    }));
  }, [results]);

  const totalCases = run
    ? run.passed_test_cases + run.failed_test_cases + run.error_test_cases
    : 0;
  const passRate = totalCases > 0 ? run!.passed_test_cases / totalCases : 0;

  // 分享 Modal
  const [shareOpen, setShareOpen] = useState(false);
  const [needPwd, setNeedPwd] = useState(false);
  const [pwd, setPwd] = useState('');
  const [shareUrl, setShareUrl] = useState('');
  const [shareExpires, setShareExpires] = useState('');

  const handleShare = async () => {
    const res = await shareMut.mutateAsync({ password: needPwd ? pwd : undefined });
    setShareUrl(window.location.origin + res.share_url);
    setShareExpires(res.expires_at);
  };

  const exportMenu: MenuProps['items'] = [
    {
      key: 'json',
      label: t.eval.exportJson,
      onClick: () => downloadEvalArtifact(name!, rid!, 'export', 'json', `eval-${rid}.json`),
    },
    {
      key: 'csv',
      label: t.eval.exportCsv,
      onClick: () => downloadEvalArtifact(name!, rid!, 'export', 'csv', `eval-${rid}.csv`),
    },
    {
      key: 'markdown',
      label: t.eval.exportMarkdown,
      onClick: () => downloadEvalArtifact(name!, rid!, 'report', 'markdown', `eval-${rid}.md`),
    },
  ];

  if (runQ.isLoading) return <PageContainer><Spin /></PageContainer>;
  if (!run) return <PageContainer><Alert type="error" title={t.common.empty} /></PageContainer>;

  return (
    <PageContainer
      title={t.eval.runDetail}
      breadcrumb={{
        items: [
          { title: t.common.back, path: `/teams/${tid}/agents/${name}/eval/scenarios` },
          { title: rid },
        ],
      }}
    >
      {/* 顶部摘要 */}
      <Row gutter={16} style={{ marginBottom: 16 }}>
        <Col span={4}>
          <Statistic
            title={t.common.cancel.replace('取消', '状态')}
            valueRender={() => (
              <span style={{ color: CHART_COLORS.primary, fontWeight: 600 }}>
                {EVAL_RUN_STATUS_LABEL[run.status]}
              </span>
            )}
          />
        </Col>
        <Col span={4}>
          <div style={{ fontSize: 12, color: '#909399' }}>{t.eval.passRate}</div>
          <Progress
            type="circle"
            percent={Math.round(passRate * 100)}
            size={64}
            strokeColor={passRate >= 0.8 ? CHART_COLORS.success : passRate >= 0.5 ? CHART_COLORS.warning : CHART_COLORS.error}
          />
        </Col>
        <Col span={4}>
          <Statistic title={t.eval.totalTokens} value={run.total_tokens} />
        </Col>
        <Col span={4}>
          <Statistic title={t.eval.duration} value={(run.total_duration_ms / 1000).toFixed(1)} suffix="s" />
        </Col>
        <Col span={8} style={{ textAlign: 'right' }}>
          {isLive ? (
            <>
              <Typography.Text type="secondary">
                {progress.status === 'open' ? `${progress.progress}%` : progress.status}
              </Typography.Text>{' '}
              <Button danger onClick={() => cancelMut.mutate()} loading={cancelMut.isPending}>
                {t.eval.cancelRun}
              </Button>{' '}
            </>
          ) : null}
          <Button icon={<ShareAltOutlined />} onClick={() => setShareOpen(true)}>
            {t.eval.share}
          </Button>{' '}
          <Dropdown menu={{ items: exportMenu }}>
            <Button icon={<DownloadOutlined />}>
              {t.eval.export}
            </Button>
          </Dropdown>
        </Col>
      </Row>

      {/* 中部时间线 */}
      <Typography.Title level={5}>{t.eval.timeline}</Typography.Title>
      <RunProgressTimeline results={results} />

      {/* 下方图表 */}
      <Row gutter={16} style={{ marginTop: 24 }}>
        <Col span={8}>
          <Typography.Text strong>{t.eval.toolCallChart}</Typography.Text>
          <ToolCallChart data={toolData} />
        </Col>
        <Col span={8}>
          <Typography.Text strong>{t.eval.tokenDistribution}</Typography.Text>
          <TokenDistribution data={tokenData} />
        </Col>
        <Col span={8}>
          <Typography.Text strong>{t.eval.judgeScore}</Typography.Text>
          <JudgeScoreBar data={judgeData} />
        </Col>
      </Row>

      {/* 分享 Modal */}
      <Modal
        title={t.eval.share}
        open={shareOpen}
        onCancel={() => {
          setShareOpen(false);
          setShareUrl('');
        }}
        footer={shareUrl ? [
          <Button key="close" onClick={() => { setShareOpen(false); setShareUrl(''); }}>
            {t.common.back}
          </Button>,
        ] : [
          <Button key="cancel" onClick={() => setShareOpen(false)}>{t.common.cancel}</Button>,
          <Button key="gen" type="primary" loading={shareMut.isPending} onClick={handleShare}>
            {t.eval.generateLink}
          </Button>,
        ]}
      >
        {shareUrl ? (
          <div>
            <Alert type="info" title={t.eval.linkGenerated} style={{ marginBottom: 12 }} />
            <Typography.Paragraph copyable style={{ fontSize: 16 }}>
              {shareUrl}
            </Typography.Paragraph>
            <Typography.Text type="secondary">
              {t.eval.expiresAt}: {shareExpires}
            </Typography.Text>
          </div>
        ) : (
          <div>
            <div style={{ marginBottom: 8 }}>
              <Switch checked={needPwd} onChange={setNeedPwd} /> {t.eval.needPassword}
            </div>
            {needPwd ? (
              <input
                type="password"
                placeholder={t.eval.password}
                value={pwd}
                onChange={(e) => setPwd(e.target.value)}
                style={{ width: '100%', padding: 8, borderRadius: 6, border: '1px solid #d9d9d9' }}
              />
            ) : null}
          </div>
        )}
      </Modal>
    </PageContainer>
  );
};

export default RunDetail;
