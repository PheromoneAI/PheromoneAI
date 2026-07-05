import { Alert, Button, Col, Progress, Row, Spin, Typography } from 'antd';
import { ArrowLeftOutlined } from '@ant-design/icons';
import { history, useParams, useSearchParams } from '@umijs/max';
import { useEffect, useMemo, useState } from 'react';
import type { FC } from 'react';
import PageContainer from '@/components/PageContainer';
import DiffTable, { type DiffRow } from '@/components/eval/DiffTable';
import { t } from '@/locales/zh-CN';
import { useCompareEvalRuns } from '@/services/api/evalCompare';
import { useEvalRun } from '@/services/api/evalRun';

/** 从 EvalRun 算 RunSummary（pass_rate / total_tokens / duration / tool_accuracy） */
function runToSummary(r: API.EvalRun): {
  pass_rate: number;
  total_tokens: number;
  duration_ms: number;
  tool_accuracy: number;
} {
  const total = r.passed_test_cases + r.failed_test_cases + r.error_test_cases;
  const passRate = total > 0 ? r.passed_test_cases / total : 0;
  const stepsTotal = r.passed_steps + r.failed_steps;
  const toolAcc = stepsTotal > 0 ? r.passed_steps / stepsTotal : 0;
  return {
    pass_rate: passRate,
    total_tokens: r.total_tokens,
    duration_ms: r.total_duration_ms,
    tool_accuracy: toolAcc,
  };
}

const Compare: FC = () => {
  const { name, tid } = useParams<{ name: string; tid: string }>();
  const [searchParams] = useSearchParams();
  const runsParam = searchParams.get('runs') ?? '';
  const [runA, runB] = runsParam.split(',');
  const compareMut = useCompareEvalRuns(name!);

  const runAQ = useEvalRun(name, runA);
  const runBQ = useEvalRun(name, runB);

  const [submitted, setSubmitted] = useState(false);
  useEffect(() => {
    if (!submitted && runA && runB && runAQ.data && runBQ.data) {
      setSubmitted(true);
      compareMut.mutate({ run_id_a: runA, run_id_b: runB });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [submitted, runA, runB, runAQ.data, runBQ.data]);

  const comp = compareMut.data;
  const sumA = runAQ.data ? runToSummary(runAQ.data.run) : null;
  const sumB = runBQ.data ? runToSummary(runBQ.data.run) : null;

  const diffRows: DiffRow[] = useMemo(() => {
    if (!sumA || !sumB) return [];
    return [
      { metric: t.eval.passRate, a: sumA.pass_rate, b: sumB.pass_rate, higherIsBetter: true, format: 'percent' },
      { metric: t.eval.totalTokens, a: sumA.total_tokens, b: sumB.total_tokens, higherIsBetter: false, format: 'int' },
      { metric: t.eval.duration, a: sumA.duration_ms, b: sumB.duration_ms, higherIsBetter: false, format: 'int' },
      { metric: t.eval.toolCallChart, a: sumA.tool_accuracy, b: sumB.tool_accuracy, higherIsBetter: true, format: 'percent' },
    ];
  }, [sumA, sumB]);

  const suggestionAlert = (() => {
    if (!comp) return null;
    const map: Record<string, { type: 'success' | 'info' | 'warning'; text: string }> = {
      recommended_to_switch: { type: 'success', text: t.eval.suggestSwitch },
      neutral: { type: 'info', text: t.eval.suggestNeutral },
      not_recommended: { type: 'warning', text: t.eval.suggestNotRecommended },
    };
    const cfg = map[comp.suggestion] ?? map.neutral!;
    return <Alert type={cfg.type} title={cfg.text} showIcon />;
  })();

  const passA = sumA ? sumA.pass_rate * 100 : 0;
  const passB = sumB ? sumB.pass_rate * 100 : 0;

  return (
    <PageContainer
      title={t.eval.compareTitle}
      breadcrumb={{
        items: [
          { title: t.common.back, path: `/teams/${tid}/agents/${name}/eval/scenarios` },
          { title: t.eval.compare },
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

      {runAQ.isLoading || runBQ.isLoading || compareMut.isPending ? <Spin /> : null}

      {comp && sumA && sumB ? (
        <div>
          <Typography.Title level={5}>{t.eval.runA} vs {t.eval.runB}</Typography.Title>
          <DiffTable rows={diffRows} />

          {/* 通过率进度条 */}
          <div style={{ marginTop: 24 }}>
            <Typography.Text strong>{t.eval.passRate}</Typography.Text>
            <Row gutter={16} style={{ marginTop: 8 }}>
              <Col span={12}>
                <div>{t.eval.runA}</div>
                <Progress percent={Math.round(passA)} strokeColor="#1677FF" />
              </Col>
              <Col span={12}>
                <div>{t.eval.runB}</div>
                <Progress percent={Math.round(passB)} strokeColor="#22C55E" />
              </Col>
            </Row>
          </div>

          {/* 用例对齐 */}
          <div style={{ marginTop: 24 }}>
            <Typography.Title level={5}>{t.eval.caseAlignment}</Typography.Title>
            <Row gutter={8}>
              <Col span={12}>
                <Typography.Text strong>{t.eval.runA}</Typography.Text>
                <CaseList results={runAQ.data?.results ?? []} />
              </Col>
              <Col span={12}>
                <Typography.Text strong>{t.eval.runB}</Typography.Text>
                <CaseList results={runBQ.data?.results ?? []} />
              </Col>
            </Row>
          </div>

          <div style={{ marginTop: 24 }}>{suggestionAlert}</div>
        </div>
      ) : null}
    </PageContainer>
  );
};

/** 用例对齐列表：按 test_index 展示状态 */
function CaseList({ results }: { results: (API.EvalRunResult & { steps?: API.EvalStepResult[] })[] }) {
  if (!results.length) return <Typography.Text type="secondary">{t.eval.missing}</Typography.Text>;
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 4, marginTop: 8 }}>
      {results.map((r, i) => (
        <div key={r.result_id} style={{ display: 'flex', gap: 8, alignItems: 'center' }}>
          <span style={{ width: 40 }}>#{i + 1}</span>
          <span
            style={{
              color:
                r.status === 'passed' ? '#22C55E' : r.status === 'failed' ? '#EF4444' : '#FAAD14',
              fontWeight: 600,
            }}
          >
            {r.status}
          </span>
          <span style={{ color: '#909399', fontSize: 12 }}>
            {r.passed_steps}/{r.total_steps} · {r.total_tokens} tokens
          </span>
        </div>
      ))}
    </div>
  );
}

export default Compare;
