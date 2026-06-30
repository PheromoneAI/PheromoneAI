import { Alert, Button, Card, Col, Input, Modal, Progress, Row, Spin, Statistic, Typography } from 'antd';
import { useState } from 'react';
import type { FC } from 'react';
import RunProgressTimeline from '@/components/eval/RunProgressTimeline';
import ToolCallChart from '@/components/eval/ToolCallChart';
import TokenDistribution from '@/components/eval/TokenDistribution';
import JudgeScoreBar from '@/components/eval/JudgeScoreBar';
import { useShareReport } from '@/services/api/evalShare';
import {
  EVAL_RUN_STATUS_LABEL,
  CHART_COLORS,
} from '@/components/eval/constants';
import { t } from '@/locales/zh-CN';

/**
 * 分享报告页（独立公开路由 /share/eval/:token，无 ProLayout）。
 *
 * spec「分享报告页」：
 * - 200 → 只读 RunDetail 风格 Dashboard
 * - 401 share_password_required → 弹密码框，提交后带 X-Share-Password 重试
 * - 410 share_token_expired → 过期页
 * - 401 share_token_invalid → 无效页
 *
 * 后端返回 { run, results, steps }，steps 扁平，按 result_id 分组后喂给 RunProgressTimeline。
 */
const EvalReport: FC = () => {
  const token = window.location.pathname.split('/').pop() ?? '';
  const [password, setPassword] = useState('');
  const [pwdOpen, setPwdOpen] = useState(false);

  const reportQ = useShareReport(token, password || undefined);
  const err = reportQ.error as (Error & { code?: string; status?: number }) | undefined;

  // 401 密码缺失 → 自动弹密码框
  if (err?.code === 'share_password_required' && !pwdOpen) {
    setPwdOpen(true);
  }

  const isLoading = reportQ.isLoading;
  const isExpired = err?.code === 'share_token_expired';
  const isInvalid = err?.code === 'share_token_invalid' || (err?.status === 401 && err?.code !== 'share_password_required');

  return (
    <div style={{ maxWidth: 1200, margin: '0 auto', padding: 24 }}>
      {/* 顶部 Banner */}
      {reportQ.data ? (
        <Alert
          type="info"
          showIcon
          message={`${t.eval.shareBanner} · ${t.eval.expiresAt}: ${reportQ.data.run.completed_at ?? ''}`}
          style={{ marginBottom: 16 }}
        />
      ) : null}

      {isLoading ? <Spin /> : null}

      {isExpired ? (
        <Card>
          <Alert type="warning" message={t.eval.shareExpired} showIcon />
          <Button
            type="primary"
            style={{ marginTop: 16 }}
            onClick={() => (window.location.href = '/')}
          >
            {t.eval.visitHome}
          </Button>
        </Card>
      ) : null}

      {isInvalid ? (
        <Card>
          <Alert type="error" message={t.eval.shareInvalid} showIcon />
          <Button
            style={{ marginTop: 16 }}
            onClick={() => (window.location.href = '/')}
          >
            {t.eval.visitHome}
          </Button>
        </Card>
      ) : null}

      {reportQ.data ? <ReportDashboard data={reportQ.data} /> : null}

      {/* 密码 Modal */}
      <Modal
        title={t.eval.passwordRequired}
        open={pwdOpen}
        onCancel={() => setPwdOpen(false)}
        onOk={() => setPwdOpen(false)}
        okText={t.eval.submitPassword}
        cancelText={t.common.cancel}
      >
        <Typography.Text style={{ display: 'block', marginBottom: 8 }}>
          {t.eval.passwordRequired}
        </Typography.Text>
        <Input.Password
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          placeholder={t.eval.password}
        />
      </Modal>
    </div>
  );
};

/** 只读 Dashboard（复用 RunProgressTimeline + 图表） */
function ReportDashboard({ data }: { data: API.EvalShareReport }) {
  const { run, results, steps } = data;
  // steps 扁平 → 按 result_id 分组内嵌进 results
  const stepsByResult = new Map<string, API.EvalStepResult[]>();
  for (const s of steps) {
    const arr = stepsByResult.get(s.result_id) ?? [];
    arr.push(s);
    stepsByResult.set(s.result_id, arr);
  }
  const resultsWithSteps = results
    .map((r) => ({ ...r, steps: stepsByResult.get(r.result_id) ?? [] }))
    .sort((a, b) => a.test_index - b.test_index);

  const total = run.passed_test_cases + run.failed_test_cases + run.error_test_cases;
  const passRate = total > 0 ? run.passed_test_cases / total : 0;

  const toolData: { name: string; count: number }[] = [];
  const toolMap = new Map<string, number>();
  for (const s of steps) {
    for (const tc of s.tool_calls) {
      toolMap.set(tc.name, (toolMap.get(tc.name) ?? 0) + 1);
    }
  }
  toolMap.forEach((count, name) => toolData.push({ name, count }));

  const tokenData = resultsWithSteps.flatMap((r, i) =>
    r.steps.map((s) => ({ test_case: `#${i + 1}`, tokens: s.total_tokens })),
  );

  const judgeMap = new Map<string, { sum: number; n: number }>();
  for (const s of steps) {
    for (const [k, v] of Object.entries(s.llm_judge_scores)) {
      const e = judgeMap.get(k) ?? { sum: 0, n: 0 };
      e.sum += v;
      e.n += 1;
      judgeMap.set(k, e);
    }
  }
  const judgeData = [...judgeMap.entries()].map(([criteria, e]) => ({
    criteria,
    score: e.n ? e.sum / e.n : 0,
  }));

  return (
    <div>
      <Row gutter={16} style={{ marginBottom: 16 }}>
        <Col span={6}>
          <Statistic
            title={t.common.cancel.replace('取消', '状态')}
            value={EVAL_RUN_STATUS_LABEL[run.status]}
          />
        </Col>
        <Col span={6}>
          <div style={{ fontSize: 12, color: '#909399' }}>{t.eval.passRate}</div>
          <Progress
            type="circle"
            percent={Math.round(passRate * 100)}
            size={64}
            strokeColor={passRate >= 0.8 ? CHART_COLORS.success : passRate >= 0.5 ? CHART_COLORS.warning : CHART_COLORS.error}
          />
        </Col>
        <Col span={6}>
          <Statistic title={t.eval.totalTokens} value={run.total_tokens} />
        </Col>
        <Col span={6}>
          <Statistic title={t.eval.duration} value={(run.total_duration_ms / 1000).toFixed(1)} suffix="s" />
        </Col>
      </Row>

      <Typography.Title level={5}>{t.eval.timeline}</Typography.Title>
      <RunProgressTimeline results={resultsWithSteps} />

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
    </div>
  );
}

export default EvalReport;
