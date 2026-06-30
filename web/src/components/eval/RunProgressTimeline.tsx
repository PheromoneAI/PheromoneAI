import { Collapse, Empty, Tag, Tooltip, Typography } from 'antd';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import { EVAL_STEP_STATUS_COLOR } from './constants';

interface RunProgressTimelineProps {
  results: (API.EvalRunResult & { steps: API.EvalStepResult[] })[];
}

/**
 * 执行时间线：按 test_case 索引 Collapse 展开，内部按 step 顺序展示。
 *
 * spec「RunProgressTimeline」：用户消息（蓝气泡）→ Assistant 回复（白气泡）→
 * 工具调用折叠卡片 → 断言结果（pass 绿 ✓ / fail 红 ✗ / error 橙 ⚠）。
 */
const RunProgressTimeline: FC<RunProgressTimelineProps> = ({ results }) => {
  if (!results.length) return <Empty description={t.common.empty} />;

  const items = results.map((r, idx) => ({
    key: String(idx),
    label: (
      <span>
        {t.eval.testCase} #{idx + 1}{' '}
        <Tag color={EVAL_STEP_STATUS_COLOR[r.status]}>{r.status}</Tag>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {r.passed_steps}/{r.total_steps} steps · {r.total_tokens} tokens
        </Typography.Text>
      </span>
    ),
    children: (
      <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
        {r.steps.map((s, si) => (
          <StepBlock key={s.step_result_id} step={s} index={si} />
        ))}
      </div>
    ),
  }));

  return <Collapse items={items} defaultActiveKey={['0']} />;
};

/** 单步展示：用户消息 + Assistant 回复 + 工具调用 + 断言结果 */
function StepBlock({ step, index }: { step: API.EvalStepResult; index: number }) {
  return (
    <div
      style={{
        border: '1px solid #f0f0f0',
        borderRadius: 6,
        padding: 12,
      }}
    >
      <div style={{ display: 'flex', justifyContent: 'space-between', marginBottom: 8 }}>
        <Typography.Text strong>
          Step {index + 1}
          {step.step_description ? `: ${step.step_description}` : ''}
        </Typography.Text>
        <Tag color={EVAL_STEP_STATUS_COLOR[step.status]}>{step.status}</Tag>
      </div>

      {/* 用户消息（蓝色气泡） */}
      {step.user_message ? (
        <Bubble color="#1677FF" bg="#E6F4FF" role="user">
          {step.user_message}
        </Bubble>
      ) : null}

      {/* Assistant 回复（白色气泡） */}
      {step.ai_output ? (
        <Bubble color="#1F1F1F" bg="#F5F5F5" role="assistant">
          {step.ai_output}
        </Bubble>
      ) : null}

      {/* 工具调用 */}
      {step.tool_calls.length > 0 ? (
        <div style={{ marginTop: 8 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t.eval.toolCallChart}:
          </Typography.Text>
          <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap', marginTop: 4 }}>
            {step.tool_calls.map((tc, i) => (
              <Tooltip key={i} title={JSON.stringify(tc.args)}>
                <Tag color="blue">{tc.name}</Tag>
              </Tooltip>
            ))}
          </div>
        </div>
      ) : null}

      {/* 断言结果 */}
      {step.assertion_results.length > 0 ? (
        <div style={{ marginTop: 8 }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {t.eval.assertionType}:
          </Typography.Text>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 4, marginTop: 4 }}>
            {step.assertion_results.map((a, i) => {
              const icon = a.status === 'pass' ? '✓' : a.status === 'fail' ? '✗' : '⚠';
              const color = a.status === 'pass' ? '#22C55E' : a.status === 'fail' ? '#EF4444' : '#FAAD14';
              return (
                <div key={i} style={{ fontSize: 12 }}>
                  <span style={{ color, fontWeight: 600 }}>{icon}</span>{' '}
                  <Typography.Text style={{ fontSize: 12 }}>{a.type}</Typography.Text>
                  {a.message ? (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {' '}— {a.message}
                    </Typography.Text>
                  ) : null}
                </div>
              );
            })}
          </div>
        </div>
      ) : null}

      {step.error_message ? (
        <div style={{ marginTop: 8, color: '#EF4444', fontSize: 12 }}>
          {step.error_message}
        </div>
      ) : null}
    </div>
  );
}

/** 对话气泡 */
function Bubble({
  color,
  bg,
  children,
}: {
  color: string;
  bg: string;
  role: 'user' | 'assistant';
  children: React.ReactNode;
}) {
  return (
    <div
      style={{
        background: bg,
        color,
        padding: '8px 12px',
        borderRadius: 6,
        marginBottom: 6,
        fontSize: 13,
        whiteSpace: 'pre-wrap',
        wordBreak: 'break-word',
      }}
    >
      {children}
    </div>
  );
}

export default RunProgressTimeline;
