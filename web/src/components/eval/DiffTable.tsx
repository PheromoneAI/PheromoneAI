import { Table, Tag } from 'antd';
import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  MinusOutlined,
} from '@ant-design/icons';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import { CHART_COLORS } from './constants';

/**
 * DiffTable —— 两次评估运行的指标对比表。
 *
 * 后端 Comparison.Summary 只返回 diff 差值（B - A），不含 A/B 原始值。
 * 这里接收前端从两个 EvalRun 详情算出的 summaryA / summaryB，自行计算
 * Diff + Diff% + 方向箭头颜色（design「DiffTable 显示规则」）。
 */

export interface DiffRow {
  metric: string;
  a: number;
  b: number;
  /** 指标方向：pass_rate/tool_accuracy 越高越好；tokens/duration 越低越好 */
  higherIsBetter: boolean;
  /** 数值格式：percent | int */
  format: 'percent' | 'int';
}

function fmt(v: number, format: DiffRow['format']): string {
  if (format === 'percent') return `${(v * 100).toFixed(1)}%`;
  return v.toLocaleString();
}

/**
 * 计算 Diff%：相对 A 的变化比例（B - A）/ |A|。
 * A=0 时：B>0 返回 1（+100%），B=0 返回 0。
 */
export function diffPercent(a: number, b: number): number {
  if (a === 0) return b > 0 ? 1 : 0;
  return (b - a) / Math.abs(a);
}

/**
 * 判断一行指标是变好 / 变差 / 持平。
 * - higherIsBetter（pass_rate）：B>A 变好
 * - !higherIsBetter（tokens/duration）：B<A 变好
 */
export function diffDirection(
  a: number,
  b: number,
  higherIsBetter: boolean,
): 'better' | 'worse' | 'same' {
  if (b === a) return 'same';
  const improved = higherIsBetter ? b > a : b < a;
  return improved ? 'better' : 'worse';
}

interface DiffTableProps {
  rows: DiffRow[];
}

const DiffTable: FC<DiffTableProps> = ({ rows }) => {
  const columns = [
    { title: t.eval.metric, dataIndex: 'metric', key: 'metric' },
    {
      title: t.eval.runA,
      key: 'a',
      render: (_v: unknown, r: DiffRow) => fmt(r.a, r.format),
    },
    {
      title: t.eval.runB,
      key: 'b',
      render: (_v: unknown, r: DiffRow) => fmt(r.b, r.format),
    },
    {
      title: t.eval.diff,
      key: 'diff',
      render: (_v: unknown, r: DiffRow) => {
        const dir = diffDirection(r.a, r.b, r.higherIsBetter);
        const color =
          dir === 'same'
            ? 'default'
            : dir === 'better'
              ? CHART_COLORS.success
              : CHART_COLORS.error;
        const icon =
          dir === 'same' ? (
            <MinusOutlined />
          ) : r.b > r.a ? (
            <ArrowUpOutlined />
          ) : (
            <ArrowDownOutlined />
          );
        const diffVal = r.format === 'percent' ? r.b - r.a : r.b - r.a;
        return (
          <Tag color={color} style={{ color }}>
            {icon} {r.format === 'percent' ? fmt(diffVal, 'percent') : diffVal}
          </Tag>
        );
      },
    },
    {
      title: t.eval.diffPercent,
      key: 'diffPct',
      render: (_v: unknown, r: DiffRow) => {
        const pct = diffPercent(r.a, r.b);
        const dir = diffDirection(r.a, r.b, r.higherIsBetter);
        const color =
          dir === 'same'
            ? 'default'
            : dir === 'better'
              ? CHART_COLORS.success
              : CHART_COLORS.error;
        const sign = pct > 0 ? '+' : '';
        return <Tag color={color}>{sign}{(pct * 100).toFixed(1)}%</Tag>;
      },
    },
  ];

  return (
    <Table
      size="middle"
      rowKey="metric"
      dataSource={rows}
      columns={columns}
      pagination={false}
    />
  );
};

export default DiffTable;
