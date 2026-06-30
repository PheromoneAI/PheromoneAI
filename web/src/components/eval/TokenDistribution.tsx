import { Box } from '@ant-design/charts';
import { Empty } from 'antd';
import type { FC } from 'react';
import { t } from '@/locales/zh-CN';
import { CHART_COLORS } from './constants';

interface TokenDistributionProps {
  /** 每个 test_case 的 token 观测点（一个 test_case 多步 → 多点） */
  data: { test_case: string; tokens: number }[];
}

/**
 * Token 分布箱线图（@ant-design/charts Box）。
 * 按 test_case 分组展示 token 分布，spec「TokenDistribution」。
 */
const TokenDistribution: FC<TokenDistributionProps> = ({ data }) => {
  if (!data.length) return <Empty description={t.common.empty} />;
  return (
    <Box
      data={data}
      xField="test_case"
      yField="tokens"
      height={220}
      color={CHART_COLORS.primary}
      axis={{
        x: { title: false },
        y: { title: false },
      }}
    />
  );
};

export default TokenDistribution;
