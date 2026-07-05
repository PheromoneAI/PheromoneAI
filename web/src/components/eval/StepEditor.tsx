import { Button, Card, Input, Select, Space, Tooltip, Typography } from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DeleteOutlined,
  PlusOutlined,
} from '@ant-design/icons';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import AssertionEditor from './AssertionEditor';

interface StepEditorProps {
  step: API.StepDef;
  index: number;
  total: number;
  onChange: (step: API.StepDef) => void;
  onRemove: () => void;
  onMoveUp: () => void;
  onMoveDown: () => void;
}

/**
 * 单步骤编辑器。
 *
 * design「StepEditor」：两种类型——用户消息（user_message 文本）与注入外部事件。
 * v0.1 简化：外部事件用 JSON 文本框占位（不引 Monaco 重型编辑器，design 已列
 * 「暂不引入 jsoneditor，Monaco JSON 已够」——但为控制包体积 v0.1 用 Input.TextArea）。
 * 排序用上下移动按钮（design「步骤排序」v0.1 不引 @dnd-kit）。
 */
const StepEditor: FC<StepEditorProps> = ({
  step,
  index,
  total,
  onChange,
  onRemove,
  onMoveUp,
  onMoveDown,
}) => {
  const isExternal = step.description.startsWith('[external_event]');

  const addAssertion = () => {
    onChange({
      ...step,
      assertions: [
        ...step.assertions,
        { type: 'text_contains', config: {} },
      ],
    });
  };

  const updateAssertion = (i: number, a: API.Assertion) => {
    const next = step.assertions.slice();
    next[i] = a;
    onChange({ ...step, assertions: next });
  };

  const removeAssertion = (i: number) => {
    onChange({
      ...step,
      assertions: step.assertions.filter((_, idx) => idx !== i),
    });
  };

  return (
    <Card
      size="small"
      title={
        <Space>
          <Typography.Text strong>
            {t.eval.stepsSection} #{index + 1}
          </Typography.Text>
        </Space>
      }
      extra={
        <Space>
          <Tooltip title={t.eval.moveUp}>
            <Button
              size="small"
              icon={<ArrowUpOutlined />}
              disabled={index === 0}
              onClick={onMoveUp}
            />
          </Tooltip>
          <Tooltip title={t.eval.moveDown}>
            <Button
              size="small"
              icon={<ArrowDownOutlined />}
              disabled={index === total - 1}
              onClick={onMoveDown}
            />
          </Tooltip>
          <Tooltip title={t.eval.removeStep}>
            <Button
              size="small"
              icon={<DeleteOutlined />}
              danger
              onClick={onRemove}
            />
          </Tooltip>
        </Space>
      }
    >
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        <div>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{t.eval.stepType}</div>
          <Select
            value={isExternal ? 'external' : 'user'}
            onChange={(v) => {
              // 用 description 前缀标记外部事件类型
              const desc = step.description.replace(/^\[external_event\]\s*/, '');
              onChange({
                ...step,
                description: v === 'external' ? `[external_event] ${desc}` : desc,
              });
            }}
            style={{ width: 200 }}
            options={[
              { value: 'user', label: t.eval.userMessage },
              { value: 'external', label: t.eval.injectExternalEvent },
            ]}
          />
        </div>

        {!isExternal ? (
          <div>
            <div style={{ fontSize: 13, marginBottom: 4 }}>{t.eval.userMessage}</div>
            <Input.TextArea
              value={step.user_message}
              placeholder={t.eval.userMessagePlaceholder}
              autoSize={{ minRows: 2, maxRows: 8 }}
              onChange={(e) => onChange({ ...step, user_message: e.target.value })}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {t.eval.varPlaceholderHint}
            </Typography.Text>
          </div>
        ) : (
          <div>
            <div style={{ fontSize: 13, marginBottom: 4 }}>
              {t.eval.injectExternalEvent} (JSON)
            </div>
            <Input.TextArea
              value={step.user_message}
              placeholder='{"tool_call_id":"...","tool_name":"...","result":{}}'
              autoSize={{ minRows: 3, maxRows: 10 }}
              onChange={(e) => onChange({ ...step, user_message: e.target.value })}
            />
          </div>
        )}

        <div>
          <Typography.Text strong style={{ fontSize: 13 }}>
            {t.eval.addAssertion}
          </Typography.Text>
          <Space orientation="vertical" size={8} style={{ width: '100%', marginTop: 8 }}>
            {step.assertions.map((a, i) => (
              <div
                key={i}
                style={{
                  border: '1px solid #f0f0f0',
                  borderRadius: 6,
                  padding: 12,
                }}
              >
                <AssertionEditor
                  assertion={a}
                  onChange={(na) => updateAssertion(i, na)}
                  onRemove={() => removeAssertion(i)}
                />
              </div>
            ))}
            <Button type="dashed" icon={<PlusOutlined />} onClick={addAssertion} block>
              {t.eval.addAssertion}
            </Button>
          </Space>
        </div>
      </Space>
    </Card>
  );
};

export default StepEditor;
