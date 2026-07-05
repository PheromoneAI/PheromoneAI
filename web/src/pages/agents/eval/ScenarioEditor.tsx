import {
  Alert,
  Button,
  Col,
  Descriptions,
  Input,
  InputNumber,
  Row,
  Space,
  Spin,
  Typography,
} from 'antd';
import { ArrowLeftOutlined, PlayCircleOutlined } from '@ant-design/icons';
import { history, useParams, useSearchParams } from '@umijs/max';
import { useEffect, useState } from 'react';
import type { FC } from 'react';
import PageContainer from '@/components/PageContainer';
import StepEditor from '@/components/eval/StepEditor';
import VarSetTable from '@/components/eval/VarSetTable';
import { t } from '@/locales/zh-CN';
import { useAgent } from '@/services/api/agent';
import {
  useCreateEvalScenario,
  useEvalScenario,
  useStartEvalRun,
  useUpdateEvalScenario,
} from '@/services/api/evalScenario';

const emptyStep = (): API.StepDef => ({
  order: 0,
  description: '',
  user_message: '',
  assertions: [],
});

const ScenarioEditor: FC = () => {
  const { name, sid, tid } = useParams<{ name: string; sid?: string; tid: string }>();
  const [searchParams] = useSearchParams();
  const isEdit = !!sid && sid !== 'new';
  const runFlag = searchParams.get('run') === '1';

  const agentQ = useAgent(name);
  const scenarioQ = useEvalScenario(name, isEdit ? sid : undefined);

  const [scenarioName, setScenarioName] = useState('');
  const [description, setDescription] = useState('');
  const [steps, setSteps] = useState<API.StepDef[]>([emptyStep()]);
  const [varSets, setVarSets] = useState<Record<string, unknown>[]>([{}]);
  const [parallel, setParallel] = useState(1);

  // 编辑模式：场景数据加载后填充表单
  useEffect(() => {
    if (scenarioQ.data) {
      setScenarioName(scenarioQ.data.name);
      setDescription(scenarioQ.data.description);
      setSteps(scenarioQ.data.steps.length ? scenarioQ.data.steps : [emptyStep()]);
      setVarSets(scenarioQ.data.var_sets.length ? scenarioQ.data.var_sets : [{}]);
      const pc = scenarioQ.data.eval_config?.parallel_test_cases;
      setParallel(typeof pc === 'number' ? pc : 1);
    }
  }, [scenarioQ.data]);

  const createMut = useCreateEvalScenario(name!);
  const updateMut = useUpdateEvalScenario(name!, sid);
  const startRunMut = useStartEvalRun(name!);

  const buildPayload = (): API.EvalScenarioRequest => ({
    name: scenarioName,
    description,
    steps: steps.map((s, i) => ({ ...s, order: i })),
    var_sets: varSets,
    eval_config: { parallel_test_cases: parallel },
  });

  const handleSave = async () => {
    if (isEdit) {
      await updateMut.mutateAsync(buildPayload());
    } else {
      const created = await createMut.mutateAsync(buildPayload());
      history.replace(`/teams/${tid}/agents/${name}/eval/scenarios/${created.scenario_id}`);
    }
  };

  const handleRun = async () => {
    let targetSid = sid;
    if (!isEdit) {
      const created = await createMut.mutateAsync(buildPayload());
      targetSid = created.scenario_id;
      history.replace(`/teams/${tid}/agents/${name}/eval/scenarios/${created.scenario_id}`);
    } else {
      await updateMut.mutateAsync(buildPayload());
    }
    const res = await startRunMut.mutateAsync(targetSid!);
    history.push(`/teams/${tid}/agents/${name}/eval/runs/${res.eval_run_id}`);
  };

  // 从 URL ?run=1 自动启动运行（仅编辑模式已保存场景）
  useEffect(() => {
    if (runFlag && isEdit && sid && !startRunMut.isPending) {
      startRunMut.mutate(sid, {
        onSuccess: (res) =>
          history.replace(`/teams/${tid}/agents/${name}/eval/runs/${res.eval_run_id}`),
      });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runFlag, isEdit, sid]);

  const updateStep = (i: number, step: API.StepDef) => {
    const next = steps.slice();
    next[i] = step;
    setSteps(next);
  };
  const removeStep = (i: number) => setSteps(steps.filter((_, idx) => idx !== i));
  const moveStep = (i: number, dir: -1 | 1) => {
    const j = i + dir;
    if (j < 0 || j >= steps.length) return;
    const next = steps.slice();
    const tmp = next[i]!;
    next[i] = next[j]!;
    next[j] = tmp;
    setSteps(next);
  };

  return (
    <PageContainer
      title={isEdit ? t.eval.scenarioEditor : t.eval.scenarioEditorNew}
      breadcrumb={{
        items: [
          { title: t.common.back, path: `/teams/${tid}/agents/${name}/eval/scenarios` },
          { title: isEdit ? t.eval.scenarioEditor : t.eval.scenarioEditorNew },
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

      <Row gutter={16}>
        {/* 左：Agent 配置快照 */}
        <Col span={6}>
          <Typography.Title level={5}>{t.eval.agentSnapshot}</Typography.Title>
          <Alert type="info" title={t.eval.snapshotHint} style={{ marginBottom: 12 }} />
          {agentQ.isLoading ? <Spin /> : null}
          {agentQ.data ? (
            <Descriptions column={1} size="small" bordered>
              <Descriptions.Item label={t.eval.model}>
                {agentQ.data.model_name_display || agentQ.data.model_name || '-'}
              </Descriptions.Item>
              <Descriptions.Item label={t.eval.skills}>
                {agentQ.data.tool_groups_all
                  ? '全部'
                  : `${agentQ.data.tool_groups.length} 个`}
              </Descriptions.Item>
              <Descriptions.Item label={t.eval.soulPreview}>
                <Typography.Paragraph
                  ellipsis={{ rows: 8 }}
                  style={{ marginBottom: 0, fontSize: 12 }}
                >
                  {agentQ.data.soul}
                </Typography.Paragraph>
              </Descriptions.Item>
            </Descriptions>
          ) : null}
        </Col>

        {/* 右：编辑表单 */}
        <Col span={18}>
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            <div>
              <Typography.Title level={5}>{t.eval.basicInfo}</Typography.Title>
              <div style={{ marginBottom: 8 }}>
                <div style={{ fontSize: 13, marginBottom: 4 }}>{t.eval.scenarioName}</div>
                <Input
                  value={scenarioName}
                  onChange={(e) => setScenarioName(e.target.value)}
                  placeholder={t.eval.scenarioName}
                />
              </div>
              <div>
                <div style={{ fontSize: 13, marginBottom: 4 }}>{t.eval.scenarioDesc}</div>
                <Input.TextArea
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  autoSize={{ minRows: 2, maxRows: 4 }}
                />
              </div>
            </div>

            <div>
              <Typography.Title level={5}>{t.eval.evalConfig}</Typography.Title>
              <Space>
                <span>{t.eval.parallelTestCases}</span>
                <InputNumber
                  min={1}
                  max={10}
                  value={parallel}
                  onChange={(v) => setParallel(v ?? 1)}
                />
              </Space>
            </div>

            <div>
              <Typography.Title level={5}>{t.eval.stepsSection}</Typography.Title>
              <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                {steps.map((s, i) => (
                  <StepEditor
                    key={i}
                    step={s}
                    index={i}
                    total={steps.length}
                    onChange={(ns) => updateStep(i, ns)}
                    onRemove={() => removeStep(i)}
                    onMoveUp={() => moveStep(i, -1)}
                    onMoveDown={() => moveStep(i, 1)}
                  />
                ))}
                <Button
                  type="dashed"
                  block
                  onClick={() => setSteps([...steps, emptyStep()])}
                >
                  + {t.eval.addStep}
                </Button>
              </Space>
            </div>

            <div>
              <Typography.Title level={5}>{t.eval.varSetsSection}</Typography.Title>
              <VarSetTable steps={steps} varSets={varSets} onChange={setVarSets} />
            </div>

            <Space>
              <Button type="primary" onClick={handleSave} loading={createMut.isPending || updateMut.isPending}>
                {t.common.save}
              </Button>
              <Button
                icon={<PlayCircleOutlined />}
                onClick={handleRun}
                loading={startRunMut.isPending}
              >
                {t.eval.run}
              </Button>
            </Space>
          </Space>
        </Col>
      </Row>
    </PageContainer>
  );
};

export default ScenarioEditor;
