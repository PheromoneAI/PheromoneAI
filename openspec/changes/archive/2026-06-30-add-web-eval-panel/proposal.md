# Change: Web 评估面板

## Why

`eval-panel` 后端能力（场景 / 断言 / Judge / 运行 / 模板 / 分享 / 对比）已由 `add-eval-system` 实现。`web-frontend` spec 定义了评估 UI（spec § "评估 Tab"）。

本 proposal 实现完整评估面板：

1. 场景列表（左右两栏 + 7 天质量趋势 sparkline）
2. 场景编辑器（基本信息 + 步骤 + 变量集 + 断言）
3. 运行 Dashboard（顶部摘要 + 时间线 + 工具调用 / Token / Judge 可视化）
4. 对比视图（Diff 表 + 进度条 + 自动切换建议）
5. 模板市场（卡片 + 分类 + 搜索）
6. 分享报告页（独立路由，无需登录）

完成本 proposal 后 v0.1 Web 端全部到位。

## What Changes

- 新增页面：
  - `src/pages/agents/eval/ScenarioList.tsx` — 左右两栏
  - `src/pages/agents/eval/ScenarioEditor.tsx` — 场景编辑
  - `src/pages/agents/eval/RunDetail.tsx` — 运行 Dashboard
  - `src/pages/agents/eval/Compare.tsx` — 对比视图
  - `src/pages/agents/eval/Templates.tsx` — 模板市场
  - `src/pages/share/EvalReport.tsx` — 分享报告（独立路由 `/share/eval/:token`）
- 新增组件：
  - `src/components/eval/ScenarioCard.tsx`
  - `src/components/eval/StepEditor.tsx`
  - `src/components/eval/AssertionEditor.tsx`
  - `src/components/eval/VarSetTable.tsx`
  - `src/components/eval/RunProgressTimeline.tsx`
  - `src/components/eval/ToolCallChart.tsx` （@ant-design/charts）
  - `src/components/eval/TokenDistribution.tsx`
  - `src/components/eval/JudgeScoreBar.tsx`
  - `src/components/eval/DiffTable.tsx`
- 新增 hooks：
  - `src/services/api/evalScenario.ts`
  - `src/services/api/evalRun.ts`
  - `src/services/api/evalTemplate.ts`
  - `src/services/api/evalShare.ts`
  - `src/services/api/evalCompare.ts`
  - `src/hooks/useEvalProgress.ts` — 包装 useSSE 订阅评估进度
- 集成 @ant-design/charts
- 替换 `add-web-agent-detail-tabs` 的 EvalTab 占位

## Impact

- 影响 spec：`web-frontend` ADDED Requirements（评估页面结构、ScenarioEditor 表单细节、RunDetail Dashboard 图表、Compare 算法、分享报告页路由）
- 影响代码：
  - 新建 `web/src/pages/agents/eval/*`
  - 新建 `web/src/pages/share/EvalReport.tsx`
  - 新建 `web/src/components/eval/*`
  - 新建 `web/src/services/api/eval*.ts`
  - 修改 `web/src/pages/agents/tabs/EvalTab.tsx`：占位替换为 redirect 到 `/eval/scenarios`
  - 修改 `web/config/routes.ts`：新增 6 个评估路由 + 分享路由
  - 修改 `web/package.json`：增 `@ant-design/charts` + `dayjs`

## Dependencies

- `add-web-agent-detail-tabs`（Agent 详情 ProTabs 框架）
- `add-eval-system`（后端评估 API + SSE 进度）
- `add-web-auth-and-team-pages`（基础 HTTP / 状态管理）

## Non-goals

- 不实现"评估调度"UI（定时回归，v0.2）
- 不实现"评估 A/B 实验"UI（compare 端点已够，无单独 A/B 框架）
- 不实现"评估数据集 CSV 导入"UI（v0.2，目前 var_sets 手工填）
- 不实现"评估告警阈值"配置（v0.2）
- 不实现"评估事件实时按用例切片视图"（v0.2，仅按测试用例顺序展开）
- 不实现"评估报告 PDF 导出"（仅 JSON / CSV / Markdown / HTML）
- 不实现"对比超过 2 个 run"（v0.2，仅两两对比）
