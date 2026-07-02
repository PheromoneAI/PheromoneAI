# Spec Delta: web-frontend

## ADDED Requirements

### Requirement: EvalTab 替换为 Redirect

系统 SHALL 在 `add-web-eval-panel` 部署后将 `add-web-agent-detail-tabs` 中的 EvalTab 占位替换为 redirect 到 `/agents/{name}/eval/scenarios`。

#### Scenario: 自动跳转

- **WHEN** 用户进入 `/agents/{name}/eval`
- **THEN** useEffect redirect 到 `/agents/{name}/eval/scenarios`
- **AND** 浏览器历史栈用 replace 不留 `/eval` 这一层

### Requirement: 场景列表左右两栏

系统 SHALL 在 `/agents/:name/eval/scenarios` 用左右两栏布局：左侧场景卡片列表，右侧选中场景的运行历史 + 7 天通过率 sparkline。

#### Scenario: 布局结构

- **GIVEN** ScenarioList 页
- **THEN** ProPageContainer 内 Row 8/16：
  - 左 8/24：ProList 场景卡片 + 顶部「新建」「从模板创建」按钮
  - 右 16/24：选中场景的运行历史 ProTable + Tiny Line sparkline

#### Scenario: 未选中态

- **WHEN** 用户未选择任何场景
- **THEN** 右侧 Empty 展示「请选择一个评估场景查看运行历史」

#### Scenario: 选中场景

- **WHEN** 用户点击左侧场景卡片
- **THEN** 右侧加载该场景的运行历史（最多 20 条）
- **AND** 顶部 sparkline 展示最近 7 天通过率趋势

#### Scenario: ScenarioCard 字段

- **WHEN** 渲染场景卡片
- **THEN** 含：name、description（截断）、最近运行通过率 Tag、用例数 + 步骤数、操作下拉

### Requirement: 场景编辑器左右分栏

系统 SHALL 在 ScenarioEditor 用左右分栏布局：左侧 Agent 配置快照（只读），右侧场景编辑表单。

#### Scenario: 配置快照

- **GIVEN** 左侧 ProDescriptions
- **THEN** 展示当前 Agent：
  - model 显示名
  - tool_groups / skills / mcp_servers 数量
  - SOUL.md 预览（前 500 字)
- **AND** 配置变更后场景断言阈值可能需要调整（提示信息）

#### Scenario: 编辑表单结构

- **GIVEN** 右侧表单
- **THEN** 分组：
  - 基本信息（name、description、template_id 只读）
  - eval_config（parallel_test_cases InputNumber 等）
  - 步骤区（StepEditor 数组）
  - 变量集（VarSetTable）

#### Scenario: 步骤动态列提取

- **WHEN** steps 中 user_message 含 `{{var}}` 占位符
- **THEN** VarSetTable 自动提取所有变量名作为列定义
- **AND** 添加新行时所有列必填

### Requirement: StepEditor 类型切换

系统 SHALL 在 StepEditor 提供两种步骤类型：用户消息 与 注入外部事件，对应不同字段。

#### Scenario: 用户消息

- **WHEN** 选择「用户消息」
- **THEN** 显示 Monaco markdown 编辑器（user_message）
- **AND** 占位符提示 `{{var_name}}` Tooltip 解释

#### Scenario: 外部事件注入

- **WHEN** 选择「注入外部事件」
- **THEN** 显示 ProForm 字段：tool_call_id, tool_name, server, result_body (Monaco JSON)
- **AND** 不显示 user_message

#### Scenario: 添加断言

- **WHEN** 点击「添加断言」
- **THEN** 弹出 AssertionEditor 弹窗
- **AND** 提交后断言添加到当前步骤的 assertions 数组

### Requirement: AssertionEditor 类型驱动

系统 SHALL 在 AssertionEditor 根据选择的断言 type 动态渲染对应配置字段（17 种断言类型）。

#### Scenario: type 切换

- **WHEN** 用户选择 type=tool_called
- **THEN** 渲染 ProFormSelect (tool name)

- **WHEN** 切换为 type=text_contains
- **THEN** 渲染 ProFormList (字符串数组)

- **WHEN** 切换为 type=llm_judge
- **THEN** 渲染 ProFormText (criteria) + ProFormDigit (threshold 0-1)

#### Scenario: 字段持久化

- **WHEN** 用户切换类型后再切回
- **THEN** 之前填写的字段值保留（局部 state）

### Requirement: RunDetail Dashboard

系统 SHALL 在 RunDetail 提供顶部摘要 + 时间线 + 可视化图表三层布局，运行中实时更新。

#### Scenario: 顶部摘要

- **GIVEN** RunDetail
- **THEN** StatisticCard 行展示：
  - 状态（pending/running/success/failed/cancelled）
  - 通过率（环形 Progress 百分比）
  - Total Tokens
  - 总耗时
  - 按钮组：取消（running 时） / 分享 / 导出下拉

#### Scenario: RunProgressTimeline

- **GIVEN** 中部时间线
- **THEN** 按 test_case 索引 Collapse 展开
- **AND** 内部按 step 顺序：
  - 用户消息（蓝色气泡）
  - Assistant 回复（白色气泡）
  - 工具调用折叠卡片
  - 断言结果（pass=绿 ✓ / fail=红 ✗ / error=橙 ⚠）

#### Scenario: 可视化图表

- **GIVEN** 下方图表区
- **THEN** 三个图表：
  - ToolCallChart：工具调用次数柱状图（@ant-design/plots Column）
  - TokenDistribution：Token 分布箱线图（Box）
  - JudgeScoreBar：LLM Judge 分数条形图（Bar）

#### Scenario: 实时进度

- **WHEN** run.status ∈ {pending, running}
- **THEN** useEvalProgress Hook 订阅 SSE
- **AND** 收到 progress 事件实时更新 UI
- **AND** 收到 completed 事件后停止订阅，refetch run

### Requirement: Compare 视图

系统 SHALL 在 Compare 页提供 Diff 表 + 通过率可视化 + 按用例对齐 + 切换建议，对比两次评估运行。

#### Scenario: URL 参数

- **WHEN** 访问 `/agents/{name}/eval/compare?runs=A,B`
- **THEN** 自动调 POST `/api/agents/{name}/eval/compare` body `{run_id_a:A, run_id_b:B}`
- **AND** 拿到 comparison_id 后 GET 详情

#### Scenario: Diff 表

- **GIVEN** 顶部 DiffTable
- **THEN** 列：指标、A 值、B 值、Diff、Diff %
- **AND** Diff 显示方向箭头：
  - pass_rate 上升=绿 ↑ / 下降=红 ↓
  - tokens / duration 下降=绿 / 上升=红

#### Scenario: 通过率进度条

- **GIVEN** Diff 表下方
- **THEN** A vs B 并排进度条 + 文字标签

#### Scenario: 用例对齐

- **WHEN** 中部按 test_case index 渲染
- **THEN** 左右各一列展示 A / B 的步骤结果
- **AND** 失败步骤标红
- **AND** 缺失（A 有 B 无 或相反）标灰

#### Scenario: 切换建议 Alert

- **GIVEN** 底部 Alert
- **THEN** type 与文字按 suggestion 字段：
  - recommended_to_switch → type=success，文字「B 优于 A，建议切换」
  - neutral → type=info，"基本持平"
  - not_recommended → type=warning，"通过率下降明显，不建议切换"

### Requirement: Templates 模板市场

系统 SHALL 在 `/agents/:name/eval/templates` 提供模板浏览页，按 source（builtin / organization / mine）分类，支持搜索。

#### Scenario: 分类 Tab

- **GIVEN** Templates 页
- **THEN** Tabs：builtin / organization / mine
- **AND** 顶部搜索框（按 name + description 模糊匹配）

#### Scenario: 模板卡片

- **WHEN** 渲染 ProList 卡片
- **THEN** 每个模板含：name、description、category 标签、author
- **AND** 操作：「使用此模板」按钮

#### Scenario: 使用模板

- **WHEN** 点击「使用此模板」
- **THEN** 弹出 Modal 选目标 Agent（默认当前 Agent）+ 新场景 name
- **AND** 调 POST `/api/eval/templates/{tid}/use`
- **AND** 成功后跳新场景编辑器 `/agents/{name}/eval/scenarios/{new_sid}`

### Requirement: 分享报告页

系统 SHALL 在 `/share/eval/:token` 提供独立路由的只读评估报告页，不渲染 ProLayout，支持密码保护。

#### Scenario: 路由独立

- **WHEN** 路径 `/share/eval/:token`
- **THEN** routes 配置 `layout: false`
- **AND** SHALL NOT 渲染 Pro Layout / 菜单 / 用户头像

#### Scenario: 拉取报告

- **WHEN** 页面加载
- **THEN** GET `/share/eval/{token}`
- **AND** 返回 200 → 渲染只读 RunDetail Dashboard

#### Scenario: 401 弹密码框

- **WHEN** 后端返回 401 share_password_required
- **THEN** 弹出密码 Modal
- **AND** 用户提交后带 `X-Share-Password` header 重试

#### Scenario: 410 过期

- **WHEN** 后端返回 410 share_token_expired
- **THEN** 渲染过期页：「评估报告已过期，请联系分享者重新生成」
- **AND** 提供「访问 pheromoneai」按钮跳主页

#### Scenario: 顶部 Banner

- **WHEN** 报告加载成功
- **THEN** 顶部 Banner：「这是只读评估报告 · 由 pheromoneai 生成 · {expires_at} 过期」

### Requirement: 分享 Modal

系统 SHALL 在 RunDetail 顶部「分享」按钮触发 Modal，生成分享链接后一次性展示。

#### Scenario: Modal 字段

- **WHEN** 点击「分享」
- **THEN** 弹出 Modal：
  - 「需要密码？」Switch
  - 密码输入框（Switch=true 时启用）
  - 「生成链接」按钮

#### Scenario: 生成成功

- **WHEN** 点击生成
- **THEN** 调 POST `/share`
- **AND** 成功后 Modal 内展示 share_url（大字号 + 复制按钮）+ expires_at
- **AND** 「关闭」按钮关闭后无法再查看链接

### Requirement: 导出下拉

系统 SHALL 在 RunDetail 顶部「导出」下拉提供 JSON / CSV / Markdown 三种格式，用 file-saver 保存到本地。

#### Scenario: 导出格式

- **WHEN** 用户点击「导出 JSON」
- **THEN** fetch GET `?format=json`
- **AND** Blob 用 file-saver 保存为 `eval-{rid}.json`

#### Scenario: Markdown 报告

- **WHEN** 用户点击「下载 Markdown 报告」
- **THEN** fetch GET `?format=markdown`
- **AND** 保存为 `.md` 文件

### Requirement: @ant-design/charts 集成

系统 SHALL 集成 `@ant-design/charts`（按需引入 Line / Column / Box / Bar / Tiny Line），主题色对齐 antd token。

#### Scenario: 按需引入

- **WHEN** 组件使用图表
- **THEN** 仅导入对应图表（`import { Line } from '@ant-design/plots'`）
- **AND** 不引入完整 echarts

#### Scenario: 主题色

- **WHEN** 渲染图表
- **THEN** 颜色调色板使用 antd token：
  - primary: #1677FF
  - success: #22C55E
  - error: #EF4444

#### Scenario: Tiny Line 7 天趋势

- **WHEN** ScenarioList 右侧渲染 sparkline
- **THEN** 使用 Tiny Line（极简，无坐标轴）
- **AND** 高度固定 60px
