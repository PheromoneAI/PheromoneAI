import { describe, it, expect, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import EvalReport from './EvalReport';

// 图表组件在 jsdom 下渲染不稳定，mock 为占位
vi.mock('@ant-design/charts', () => ({
  Tiny: { Line: () => null },
  Column: () => null,
  Bar: () => null,
  Box: () => null,
}));

const validRun: API.EvalRun = {
  eval_run_id: 'er-1',
  scenario_id: 'scn-1',
  agent_id: 'a1',
  snapshot_config: {},
  status: 'completed',
  total_test_cases: 2,
  passed_test_cases: 2,
  failed_test_cases: 0,
  error_test_cases: 0,
  total_steps: 2,
  passed_steps: 2,
  failed_steps: 0,
  total_tokens: 100,
  total_duration_ms: 5000,
  avg_latency_ms: 2500,
  created_by: 'u1',
  created_at: '2026-06-01T00:00:00Z',
  completed_at: '2026-06-01T00:00:05Z',
};

const reportErr = (code: string, status: number) => {
  const e = new Error(code) as Error & { code: string; status: number };
  e.code = code;
  e.status = status;
  return e;
};

function renderReport() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={qc}>
      <EvalReport />
    </QueryClientProvider>,
  );
}

// mock 后 useShareReport 返回 currentReport（每个 it 设置）
let currentReport: { data?: API.EvalShareReport; error?: Error & { code?: string; status?: number }; isLoading: boolean } = {
  data: undefined,
  error: undefined,
  isLoading: false,
};
vi.mock('@/services/api/evalShare', () => ({
  useShareReport: () => currentReport,
  fetchShareReport: vi.fn(),
}));

describe('EvalReport 分享页', () => {
  it('410 share_token_expired → 渲染过期页', () => {
    currentReport = { data: undefined, error: reportErr('share_token_expired', 410), isLoading: false };
    renderReport();
    expect(screen.getByText('评估报告已过期，请联系分享者重新生成')).toBeInTheDocument();
  });

  it('401 share_token_invalid → 渲染无效页', () => {
    currentReport = { data: undefined, error: reportErr('share_token_invalid', 401), isLoading: false };
    renderReport();
    expect(screen.getByText('分享链接无效')).toBeInTheDocument();
  });

  it('401 share_password_required → 弹密码框', () => {
    currentReport = { data: undefined, error: reportErr('share_password_required', 401), isLoading: false };
    renderReport();
    // Modal title + body 都含该文本
    expect(screen.getAllByText('该报告需要密码访问').length).toBeGreaterThan(0);
  });

  it('200 → 渲染只读 Dashboard（顶部 Banner + 状态）', () => {
    currentReport = {
      data: { run: validRun, results: [], steps: [] },
      error: undefined,
      isLoading: false,
    };
    renderReport();
    expect(screen.getByText(/这是只读评估报告/)).toBeInTheDocument();
    // 状态已完成（Statistic 渲染）
    expect(screen.getAllByText('已完成').length).toBeGreaterThan(0);
  });
});
