import { Input, InputNumber, Select, Space, Tooltip } from 'antd';
import { DeleteOutlined } from '@ant-design/icons';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import {
  ASSERTION_TYPES,
  ASSERTION_TYPE_MAP,
  type AssertionFieldSchema,
} from './constants';

interface AssertionEditorProps {
  assertion: API.Assertion;
  /** 配置变更回调（type 或 config 变更） */
  onChange: (a: API.Assertion) => void;
  /** 删除本断言 */
  onRemove?: () => void;
}

/** 按 field.kind 渲染对应输入控件 */
function FieldInput({
  field,
  value,
  onChange,
}: {
  field: AssertionFieldSchema;
  value: unknown;
  onChange: (v: unknown) => void;
}) {
  const label = (
    <span>
      {field.label}
      {field.tooltip ? <Tooltip title={field.tooltip}> ℹ️</Tooltip> : null}
    </span>
  );
  switch (field.kind) {
    case 'number':
      return (
        <div>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{label}</div>
          <InputNumber
            value={typeof value === 'number' ? value : undefined}
            onChange={(v) => onChange(v ?? 0)}
            style={{ width: '100%' }}
            step={field.key === 'threshold' ? 0.1 : 1}
          />
        </div>
      );
    case 'stringArray':
      return (
        <div>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{label}</div>
          <Input
            value={Array.isArray(value) ? (value as string[]).join(',') : ''}
            placeholder={field.placeholder}
            onChange={(e) =>
              onChange(
                e.target.value
                  .split(',')
                  .map((s) => s.trim())
                  .filter(Boolean),
              )
            }
          />
        </div>
      );
    case 'map':
      return (
        <div>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{label}</div>
          <Input.TextArea
            value={
              typeof value === 'string'
                ? value
                : value
                  ? JSON.stringify(value)
                  : ''
            }
            placeholder='{"key":"value"}'
            autoSize={{ minRows: 2, maxRows: 6 }}
            onChange={(e) => {
              try {
                onChange(e.target.value ? JSON.parse(e.target.value) : {});
              } catch {
                // 编辑中 JSON 不完整，原样存字符串，提交前校验
                onChange(e.target.value);
              }
            }}
          />
        </div>
      );
    case 'string':
    default:
      return (
        <div>
          <div style={{ fontSize: 13, marginBottom: 4 }}>{label}</div>
          <Input
            value={typeof value === 'string' ? value : ''}
            placeholder={field.placeholder}
            onChange={(e) => onChange(e.target.value)}
          />
        </div>
      );
  }
}

/**
 * 单条断言编辑器：type 下拉 + 类型驱动的 config 字段。
 *
 * design「断言编辑表单」：17 种断言每种字段不同，统一 schema 驱动渲染。
 * 切换 type 时保留旧 config（局部 state 由父级持有），切回可见旧值。
 */
const AssertionEditor: FC<AssertionEditorProps> = ({
  assertion,
  onChange,
  onRemove,
}) => {
  const meta = ASSERTION_TYPE_MAP[assertion.type];

  const setType = (type: string) => {
    onChange({ ...assertion, type: type as API.AssertionType });
  };

  const setConfig = (key: string, value: unknown) => {
    onChange({
      ...assertion,
      config: { ...assertion.config, [key]: value },
    });
  };

  return (
    <Space orientation="vertical" size={8} style={{ width: '100%' }}>
      <Space style={{ width: '100%', justifyContent: 'space-between' }}>
        <Select
          value={assertion.type}
          onChange={setType}
          style={{ minWidth: 200 }}
          options={ASSERTION_TYPES.map((m) => ({
            value: m.type,
            label: m.llm ? `${m.label}（LLM）` : m.label,
          }))}
        />
        {onRemove ? (
          <Tooltip title={t.eval.removeStep}>
            <DeleteOutlined onClick={onRemove} style={{ color: '#EF4444' }} />
          </Tooltip>
        ) : null}
      </Space>
      {meta?.fields.map((field) => (
        <FieldInput
          key={field.key}
          field={field}
          value={assertion.config?.[field.key]}
          onChange={(v) => setConfig(field.key, v)}
        />
      ))}
    </Space>
  );
};

export default AssertionEditor;
