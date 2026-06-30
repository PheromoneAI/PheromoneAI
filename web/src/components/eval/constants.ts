import { t } from '@/locales/zh-CN';

/**
 * 评估面板共享常量：断言类型元数据、状态徽章配色、图表主题色。
 *
 * 断言分两类：12 确定性（assertionCheckers）+ 5 LLM-judge（judge.go）。
 * AssertionEditor 按 type 渲染对应 config 字段，这里集中描述每种类型的
 * 配置字段 schema，驱动表单渲染（design「断言编辑表单」）。
 *
 * API 是全局 namespace（services/typings.d.ts declare namespace），无需 import。
 */

export interface AssertionFieldSchema {
  /** config key */
  key: string;
  /** 中文 label */
  label: string;
  /** 字段类型：string / stringArray / number / map */
  kind: 'string' | 'stringArray' | 'number' | 'map';
  placeholder?: string;
  tooltip?: string;
}

export interface AssertionTypeMeta {
  type: API.AssertionType;
  label: string;
  /** 是否 LLM-judge 类（5 种） */
  llm?: boolean;
  fields: AssertionFieldSchema[];
}

/** 17 种断言类型元数据（顺序：12 确定性 + 5 LLM-judge） */
export const ASSERTION_TYPES: AssertionTypeMeta[] = [
  {
    type: 'tool_called',
    label: '调用了工具',
    fields: [{ key: 'tool_name', label: t.eval.toolName, kind: 'string' }],
  },
  {
    type: 'tool_not_called',
    label: '未调用工具',
    fields: [{ key: 'tool_name', label: t.eval.toolName, kind: 'string' }],
  },
  {
    type: 'tool_sequence',
    label: '工具调用顺序',
    fields: [
      {
        key: 'sequence',
        label: t.eval.sequence,
        kind: 'stringArray',
        placeholder: 'tool_a,tool_b',
      },
    ],
  },
  {
    type: 'tool_call_count',
    label: '工具调用次数',
    fields: [{ key: 'count', label: t.eval.count, kind: 'number' }],
  },
  {
    type: 'tool_arg_match',
    label: '工具参数匹配',
    fields: [
      { key: 'tool_name', label: t.eval.toolName, kind: 'string' },
      { key: 'args', label: t.eval.args, kind: 'map' },
    ],
  },
  {
    type: 'text_contains',
    label: '文本包含',
    fields: [{ key: 'text', label: t.eval.text, kind: 'string' }],
  },
  {
    type: 'text_not_contains',
    label: '文本不包含',
    fields: [{ key: 'text', label: t.eval.text, kind: 'string' }],
  },
  {
    type: 'text_regex',
    label: '正则匹配',
    fields: [{ key: 'pattern', label: t.eval.pattern, kind: 'string' }],
  },
  { type: 'is_json', label: '输出是 JSON', fields: [] },
  {
    type: 'latency_max',
    label: '最大延迟',
    fields: [{ key: 'ms', label: t.eval.maxLatency, kind: 'number' }],
  },
  {
    type: 'token_max',
    label: '最大 Token',
    fields: [{ key: 'tokens', label: t.eval.maxTokens, kind: 'number' }],
  },
  {
    type: 'cost_max',
    label: '最大成本',
    fields: [{ key: 'cost', label: t.eval.maxCost, kind: 'number' }],
  },
  {
    type: 'llm_judge',
    label: 'LLM 评判',
    llm: true,
    fields: [
      { key: 'criteria', label: t.eval.criteria, kind: 'string' },
      { key: 'threshold', label: t.eval.threshold, kind: 'number', tooltip: '0-1' },
    ],
  },
  {
    type: 'similarity',
    label: '相似度',
    llm: true,
    fields: [
      { key: 'expected', label: t.eval.expectedText, kind: 'string' },
      { key: 'threshold', label: t.eval.threshold, kind: 'number' },
    ],
  },
  { type: 'factuality', label: '事实性', llm: true, fields: [{ key: 'criteria', label: t.eval.criteria, kind: 'string' }] },
  { type: 'soul_compliance', label: 'SOUL 合规', llm: true, fields: [{ key: 'threshold', label: t.eval.threshold, kind: 'number' }] },
  { type: 'refusal_check', label: '拒答检查', llm: true, fields: [{ key: 'threshold', label: t.eval.threshold, kind: 'number' }] },
];

export const ASSERTION_TYPE_MAP: Record<string, AssertionTypeMeta> =
  Object.fromEntries(ASSERTION_TYPES.map((m) => [m.type, m]));

/** eval 运行状态徽章配色（completed 非 success） */
export const EVAL_RUN_STATUS_COLOR: Record<API.EvalRunStatus, string> = {
  pending: 'default',
  running: 'processing',
  completed: 'green',
  failed: 'red',
  cancelled: 'orange',
};

export const EVAL_RUN_STATUS_LABEL: Record<API.EvalRunStatus, string> = {
  pending: '等待中',
  running: '运行中',
  completed: '已完成',
  failed: '失败',
  cancelled: '已取消',
};

/** 单步结果状态徽章 */
export const EVAL_STEP_STATUS_COLOR: Record<API.EvalStepStatus, string> = {
  pending: 'default',
  running: 'processing',
  passed: 'green',
  failed: 'red',
  error: 'orange',
};

/** 图表主题色（spec：对齐 antd token） */
export const CHART_COLORS = {
  primary: '#1677FF',
  success: '#22C55E',
  error: '#EF4444',
  warning: '#FAAD14',
};

/**
 * 从 steps 中提取所有 {{var}} 占位符变量名（去重保序）。
 * VarSetTable 用它生成动态列（design「步骤动态列提取」）。
 */
export function extractVarNames(steps: API.StepDef[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const re = /\{\{\s*([\w.]+)\s*\}\}/g;
  for (const step of steps) {
    let m: RegExpExecArray | null;
    re.lastIndex = 0;
    while ((m = re.exec(step.user_message)) !== null) {
      const name = m[1]!;
      if (!seen.has(name)) {
        seen.add(name);
        out.push(name);
      }
    }
  }
  return out;
}
