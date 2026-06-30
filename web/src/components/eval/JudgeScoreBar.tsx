import { Bar } from '@ant-design/charts';
import { Empty } from 'antd';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import { CHART_COLORS } from './constants';

interface JudgeScoreBarProps {
  /** 判据名 → 平均分（0-1） */
  data: { criteria: string; score: number }[];
}

/**
 * LLM Judge 分数条形图（@ant-design/charts Bar）。
 * spec「JudgeScoreBar」。
 */
const JudgeScoreBar: FC<JudgeScoreBarProps> = ({ data }) => {
  if (!data.length) return <Empty description={t.common.empty} />;
  return (
    <Bar
      data={data}
      xField="score"
      yField="criteria"
      height={220}
      color={CHART_COLORS.primary}
      axis={{
        x: { title: false, min: 0, max: 1 },
        y: { title: false },
      }}
    />
  );
};

export default JudgeScoreBar;
