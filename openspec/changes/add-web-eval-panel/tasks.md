# Tasks

## 1. 路由配置

- [ ] 1.1 `web/config/routes.ts` 新增：
  - `/agents/:name/eval/scenarios` → ScenarioList
  - `/agents/:name/eval/scenarios/new` → ScenarioEditor (mode=create)
  - `/agents/:name/eval/scenarios/:sid` → ScenarioEditor (mode=edit)
  - `/agents/:name/eval/runs/:rid` → RunDetail
  - `/agents/:name/eval/compare?runs=A,B` → Compare
  - `/agents/:name/eval/templates` → Templates
  - `/share/eval/:token` → EvalReport (无 access 限制)

## 2. EvalTab 替换

- [ ] 2.1 修改 `src/pages/agents/tabs/EvalTab.tsx`：
  - 取消占位 Empty
  - 直接 redirect 到 `/agents/{name}/eval/scenarios`
- [ ] 2.2 或保留 EvalTab 作为壳，内部 nested route 渲染评估页面

## 3. ScenarioList 页

- [ ] 3.1 `src/pages/agents/eval/ScenarioList.tsx`：
  - ProPageContainer
  - 左右两栏（Row 8/16）：
    - 左侧 ProList 场景卡片（ScenarioCard），含「新建」「从模板创建」按钮
    - 右侧选中场景的运行历史 ProTable + 7 天质量趋势 sparkline (@ant-design/charts Tiny Line)
  - 中间状态：未选中场景时右侧 Empty

## 4. ScenarioCard 组件

- [ ] 4.1 `src/components/eval/ScenarioCard.tsx`：
  - 标题 + 描述
  - 底部：最近一次运行通过率（绿/橙/红）+ 用例数 + 步骤数
  - 操作：编辑 / 运行 / 删除 / 复制

## 5. ScenarioEditor 页

- [ ] 5.1 `src/pages/agents/eval/ScenarioEditor.tsx`：
  - ProPageContainer
  - 顶部分栏：左侧 ProDescriptions 显示当前 Agent 配置快照（model / skills / soul preview）
  - 右侧 ProForm：
    - 基本信息（name、description、template_id 只读）
    - eval_config（parallel_test_cases、其他可选参数）
    - 步骤区（StepEditor 数组，可增删改顺序）
    - 变量集（VarSetTable，行=test_case）
- [ ] 5.2 「保存」调 PUT / POST
- [ ] 5.3 「运行」按钮：调 POST `/api/agents/{name}/eval/scenarios/{sid}/runs` → 跳 RunDetail

## 6. StepEditor 组件

- [ ] 6.1 `src/components/eval/StepEditor.tsx`：
  - 类型选择：「用户消息」/「注入外部事件」
  - 编辑 user_message（Monaco markdown） 或 external_event JSON
  - 占位符提示：`{{var_name}}` + Tooltip 解释
  - 「添加断言」按钮 → AssertionEditor

## 7. AssertionEditor 组件

- [ ] 7.1 `src/components/eval/AssertionEditor.tsx`：
  - 17 种断言类型下拉（12 确定性 + 5 LLM）
  - 选择后展示对应配置字段：
    - tool_called: tool 名输入框
    - text_contains: 字符串数组
    - text_regex: pattern
    - llm_judge: criteria + threshold InputNumber
    - similarity: expected text
    - 等
  - 「测试此断言」按钮（v0.2 可选，模拟跑一次）

## 8. VarSetTable 组件

- [ ] 8.1 `src/components/eval/VarSetTable.tsx`：
  - EditableProTable
  - 列：变量名 + 多列变量值
  - 行 = 一个测试用例
  - 列从 steps 中提取的 `{{var}}` 占位符自动展开（动态列）
  - 「添加用例」按钮

## 9. RunDetail Dashboard

- [ ] 9.1 `src/pages/agents/eval/RunDetail.tsx`：
  - ProPageContainer
  - 顶部摘要 StatisticCard 行：状态、通过率（环形 Progress）、Token、耗时、按钮（取消 / 分享 / 导出）
  - 中部 RunProgressTimeline：按 test_case 展开
    - 每个 test_case 一个 Collapse
    - 内部按 step 顺序：用户消息 → Assistant 回复 → 工具调用 → 断言结果
    - 失败断言标红
  - 下方可视化：
    - ToolCallChart：工具调用次数柱状图
    - TokenDistribution：Token 分布箱线图
    - JudgeScoreBar：LLM Judge 分数条形图
- [ ] 9.2 实时进度：未完成时 useEvalProgress 订阅 SSE 更新

## 10. useEvalProgress Hook

- [ ] 10.1 `web/src/hooks/useEvalProgress.ts`：
  - 包装 useSSE 监听 `/api/agents/{name}/eval/runs/{rid}/events`
  - 维护 events: EvalProgressEvent[] 状态
  - 推断当前进度百分比（基于 test_cases_completed / total）
  - 暴露 `{events, status, progress, summary}`

## 11. Compare 页

- [ ] 11.1 `src/pages/agents/eval/Compare.tsx`：
  - URL query: `?runs=A,B`
  - 启动时调 POST `/api/agents/{name}/eval/compare`，body `{run_id_a, run_id_b}`
  - 拿到 comparison_id 后 GET 详情
- [ ] 11.2 UI 布局：
  - 顶部 Diff 表（DiffTable）：pass_rate, total_tokens, duration_ms, tool_accuracy, judge_score_avg
  - 通过率可视化进度条（A vs B 并排）
  - 中部按 test_case 对齐：A 步骤 / B 步骤左右对比，失败标红
  - 底部「切换建议」Alert（基于 suggestion 字段）

## 12. DiffTable 组件

- [ ] 12.1 `src/components/eval/DiffTable.tsx`：
  - Table 列：指标、A 值、B 值、Diff、Diff %
  - Diff 显示绿/红箭头
  - 自定义 cell 格式（pass_rate 显示百分比 + ↑↓ 图标）

## 13. Templates 页

- [ ] 13.1 `src/pages/agents/eval/Templates.tsx`：
  - ProPageContainer
  - 顶部分类 Tabs（builtin / organization / mine）+ 搜索框
  - 卡片网格（ProList）每个模板：
    - 名称 + 描述
    - 类别标签
    - 「使用此模板」按钮
- [ ] 13.2 点击「使用此模板」：
  - 弹出 Modal 选目标 Agent + 输入新场景 name
  - 调 POST `/api/eval/templates/{tid}/use`
  - 成功后跳新场景编辑器

## 14. EvalReport 分享页（独立）

- [ ] 14.1 `src/pages/share/EvalReport.tsx`：
  - 独立路由 `/share/eval/:token`，**无 ProLayout**（独立简洁页）
  - 启动调 GET `/share/eval/{token}`
  - 错误处理：
    - 401 → 弹密码框
    - 410 → 显示「报告已过期」
  - 成功 → 渲染只读 RunDetail 风格 Dashboard
- [ ] 14.2 顶部 Banner: 「这是只读评估报告，由 agentmesh 生成」

## 15. 分享 Modal

- [ ] 15.1 在 RunDetail Dashboard 顶部「分享」按钮 → 弹 Modal：
  - 「需要密码？」Switch
  - 密码输入框（Switch=true 时）
  - 「生成链接」调 POST `/share`
  - 成功后展示 share_url + 复制按钮 + expires_at
- [ ] 15.2 关闭 Modal 后链接不可再查看（一次性显示）

## 16. 导出按钮

- [ ] 16.1 RunDetail 顶部「导出」下拉：
  - 「导出 JSON」→ GET `?format=json`
  - 「导出 CSV」→ GET `?format=csv`
  - 「下载 Markdown 报告」→ GET `?format=markdown`
- [ ] 16.2 用 file-saver 保存文件

## 17. API hooks

- [ ] 17.1 `src/services/api/evalScenario.ts`：CRUD
- [ ] 17.2 `src/services/api/evalRun.ts`：list / detail / cancel
- [ ] 17.3 `src/services/api/evalTemplate.ts`：list / use
- [ ] 17.4 `src/services/api/evalShare.ts`：create / fetch by token
- [ ] 17.5 `src/services/api/evalCompare.ts`：compare / fetch by cid

## 18. @ant-design/charts 集成

- [ ] 18.1 安装包
- [ ] 18.2 按需引入 (Tiny Line, Column, Box, Bar)
- [ ] 18.3 主题色对齐 antd token

## 19. 7 天质量趋势 sparkline

- [ ] 19.1 ScenarioList 右侧选中场景时：
  - GET `/api/agents/{name}/eval/runs?scenario_id=...&days=7`
  - 用 Tiny Line 图渲染最近 7 天通过率

## 20. 测试

- [ ] 20.1 unit test：
  - StepEditor 增删步骤
  - AssertionEditor 切换类型
  - DiffTable 计算 Diff %
  - EvalReport 401 / 410 处理
- [ ] 20.2 集成测试：创建场景 → 运行 → SSE 收到 completed → Dashboard 渲染完整

## 21. 文档

- [ ] 21.1 docs/web/eval-guide.md：场景编辑流程 + 断言类型 + 模板使用
- [ ] 21.2 docs/web/eval-share.md：分享链接说明
