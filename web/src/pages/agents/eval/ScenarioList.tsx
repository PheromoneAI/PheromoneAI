import { Button, Col, Empty, Row, Space, Spin, Typography } from 'antd';
import { PlusOutlined, AppstoreOutlined } from '@ant-design/icons';
import { history, useParams } from '@umijs/max';
import { useState } from 'react';
import PageContainer from '@/components/PageContainer';
import ScenarioCard from '@/components/eval/ScenarioCard';
import { Tiny } from '@ant-design/charts';
import { t } from '@/locales/zh-CN';
import { useEvalScenarios } from '@/services/api/evalScenario';
import { useEvalRuns } from '@/services/api/evalRun';
import { EVAL_RUN_STATUS_LABEL } from '@/components/eval/constants';
import type { FC } from 'react';

/** 从 eval runs 算最近 7 天通过率趋势点 */
function buildTrend(runs: API.EvalRun[]): { day: string; rate: number }[] {
  // runs 按时间倒序（后端 ListEvalRunsByAgent）；取最近 7 天，按天聚合通过率
  const byDay = new Map<string, { pass: number; total: number }>();
  const now = new Date();
  const days: string[] = [];
  for (let i = 6; i >= 0; i--) {
    const d = new Date(now);
    d.setDate(now.getDate() - i);
    const key = d.toISOString().slice(5, 10); // MM-DD
    days.push(key);
    byDay.set(key, { pass: 0, total: 0 });
  }
  for (const r of runs) {
    const created = r.created_at ? new Date(r.created_at) : null;
    if (!created) continue;
    const key = created.toISOString().slice(5, 10);
    const slot = byDay.get(key);
    if (!slot) continue;
    const total = r.passed_test_cases + r.failed_test_cases + r.error_test_cases;
    if (total > 0) {
      slot.total += 1;
      if (r.status === 'completed' && r.passed_test_cases === total) slot.pass += 1;
      else if (r.status === 'completed') slot.pass += r.passed_test_cases / total;
    }
  }
  return days.map((day) => ({
    day,
    rate: byDay.get(day)!.total > 0
      ? byDay.get(day)!.pass / byDay.get(day)!.total
      : 0,
  }));
}

const ScenarioList: FC = () => {
  const { name, tid } = useParams<{ name: string; tid: string }>();
  const [selectedSid, setSelectedSid] = useState<string | undefined>();

  const scenariosQ = useEvalScenarios(name);
  const runsQ = useEvalRuns({
    agentName: name!,
    pageSize: 20,
  });

  const selectedScenario = scenariosQ.data?.find((s) => s.scenario_id === selectedSid);
  const scenarioRuns = (runsQ.data?.items ?? []).filter(
    (r) => r.scenario_id === selectedSid,
  );
  const trend = buildTrend(scenarioRuns);

  return (
    <PageContainer
      title={t.eval.scenarioList}
      breadcrumb={{
        items: [
          { title: name ?? '', path: `/teams/${tid}/agents/${name}` },
          { title: t.eval.scenarios },
        ],
      }}
    >
      <Space style={{ marginBottom: 16 }}>
        <Button
          type="primary"
          icon={<PlusOutlined />}
          onClick={() => history.push(`/teams/${tid}/agents/${name}/eval/scenarios/new`)}
        >
          {t.eval.newScenario}
        </Button>
        <Button
          icon={<AppstoreOutlined />}
          onClick={() => history.push(`/teams/${tid}/agents/${name}/eval/templates`)}
        >
          {t.eval.fromTemplate}
        </Button>
      </Space>

      {scenariosQ.isLoading ? <Spin /> : null}

      <Row gutter={16}>
        <Col span={8}>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {scenariosQ.data && scenariosQ.data.length > 0 ? (
              scenariosQ.data.map((s) => {
                const lastRun = (runsQ.data?.items ?? [])
                  .filter((r) => r.scenario_id === s.scenario_id)
                  .sort((a, b) => (a.created_at < b.created_at ? 1 : -1))[0];
                const lastRate = lastRun
                  ? lastRun.passed_test_cases /
                    Math.max(
                      1,
                      lastRun.passed_test_cases +
                        lastRun.failed_test_cases +
                        lastRun.error_test_cases,
                    )
                  : undefined;
                return (
                  <ScenarioCard
                    key={s.scenario_id}
                    scenario={s}
                    lastPassRate={lastRate}
                    selected={s.scenario_id === selectedSid}
                    onSelect={() => setSelectedSid(s.scenario_id)}
                    onEdit={() => history.push(`/teams/${tid}/agents/${name}/eval/scenarios/${s.scenario_id}`)}
                    onRun={() => history.push(`/teams/${tid}/agents/${name}/eval/scenarios/${s.scenario_id}?run=1`)}
                    onDuplicate={() => history.push(`/teams/${tid}/agents/${name}/eval/scenarios/${s.scenario_id}?dup=1`)}
                    onDelete={() => setSelectedSid(undefined)}
                  />
                );
              })
            ) : (
              <Empty description={t.common.empty} />
            )}
          </div>
        </Col>
        <Col span={16}>
          {!selectedScenario ? (
            <Empty description={t.eval.selectScenarioHint} style={{ marginTop: 60 }} />
          ) : (
            <div>
              <Typography.Title level={5}>{t.eval.runHistory}</Typography.Title>
              <div style={{ marginBottom: 16 }}>
                <Typography.Text type="secondary">{t.eval.qualityTrend}</Typography.Text>
                <Tiny.Line type="line" data={trend} xField="day" yField="rate" height={60} />
              </div>
              <ScenarioRunTable runs={scenarioRuns} agentName={name!} tid={tid!} />
            </div>
          )}
        </Col>
      </Row>
    </PageContainer>
  );
};

/** 选中场景的运行历史表 */
function ScenarioRunTable({
  runs,
  agentName,
  tid,
}: {
  runs: API.EvalRun[];
  agentName: string;
  tid: string;
}) {
  if (!runs.length) return <Empty description={t.eval.noRuns} />;
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      {runs.map((r) => {
        const total = r.passed_test_cases + r.failed_test_cases + r.error_test_cases;
        const rate = total > 0 ? (r.passed_test_cases / total) * 100 : 0;
        return (
          <div
            key={r.eval_run_id}
            style={{
              border: '1px solid #f0f0f0',
              borderRadius: 6,
              padding: 12,
              cursor: 'pointer',
            }}
            onClick={() => history.push(`/teams/${tid}/agents/${name ?? ''}/eval/runs/${r.eval_run_id}`)}
          >
            <Space style={{ justifyContent: 'space-between', width: '100%' }}>
              <span>
                <span
                  style={{
                    fontWeight: 600,
                    color:
                      r.status === 'completed'
                        ? '#22C55E'
                        : r.status === 'failed'
                          ? '#EF4444'
                          : r.status === 'cancelled'
                            ? '#FAAD14'
                            : '#1677FF',
                  }}
                >
                  {EVAL_RUN_STATUS_LABEL[r.status]}
                </span>
                <span style={{ color: '#909399', marginLeft: 8, fontSize: 12 }}>
                  {r.passed_test_cases}/{r.total_test_cases} · {r.total_tokens} tokens · {(r.total_duration_ms / 1000).toFixed(1)}s
                </span>
              </span>
              <span style={{ color: rate >= 80 ? '#22C55E' : rate >= 50 ? '#FAAD14' : '#EF4444', fontWeight: 600 }}>
                {rate.toFixed(0)}%
              </span>
            </Space>
            <div style={{ marginTop: 8, fontSize: 12, color: '#909399' }}>
              {agentName} · {r.created_at}
            </div>
          </div>
        );
      })}
    </div>
  );
}

export default ScenarioList;
