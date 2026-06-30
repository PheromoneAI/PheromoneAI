import { Column } from '@ant-design/charts';
import { Empty } from 'antd';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import { CHART_COLORS } from './constants';

interface ToolCallChartProps {
  /** 工具名 → 调用次数 */
  data: { name: string; count: number }[];
}

/**
 * 工具调用次数柱状图（@ant-design/charts Column）。
 * spec「可视化图表」+「主题色对齐 antd token」。
 */
const ToolCallChart: FC<ToolCallChartProps> = ({ data }) => {
  if (!data.length) return <Empty description={t.common.empty} />;
  return (
    <Column
      data={data}
      xField="name"
      yField="count"
      height={220}
      color={CHART_COLORS.primary}
      axis={{
        x: { title: false },
        y: { title: false },
      }}
    />
  );
};

export default ToolCallChart;
