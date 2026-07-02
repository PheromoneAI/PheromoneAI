# 评估面板使用指南

pheromoneai 评估面板（`/agents/:name/eval/*`）用于为 Agent 编写评估场景、运行评估、查看结果与对比。后端能力由 `add-eval-system` 提供，前端由 `add-web-eval-panel` 实现。

## 入口

Agent 详情页的「评估」Tab 会 redirect 到 `/agents/:name/eval/scenarios`（场景列表）。也可直接访问该 URL。

## 场景列表

左右两栏布局：

- **左侧**：场景卡片列表。每张卡片显示名称、描述、最近一次运行通过率（绿 ≥80% / 橙 ≥50% / 红 <50%）、用例数、步骤数。操作：编辑 / 运行 / 复制 / 删除（下拉菜单）。
- **右侧**：选中场景的运行历史（最多 20 条）+ 最近 7 天通过率趋势 sparkline。

顶部按钮：「新建场景」跳编辑器；「从模板创建」跳模板市场。

## 场景编辑器

左右分栏：

- **左侧**：Agent 配置快照（只读）——模型、技能数量、SOUL 预览。提示：若 Agent 配置变更，场景断言阈值可能需要调整。
- **右侧**：编辑表单
  - 基本信息：名称、描述
  - 评估配置：并行用例数（1=串行）
  - 步骤区：StepEditor 数组（可增删 + 上下移动排序）
  - 变量集：VarSetTable（行=测试用例，列从步骤的 `{{var}}` 占位符自动提取）

### 步骤类型

- **用户消息**：`{{var_name}}` 占位符引用变量集列。
- **注入外部事件**：JSON 文本（`{tool_call_id, tool_name, result}`）。

### 断言（17 种）

12 确定性断言 + 5 LLM-judge 断言。每种类型有专属配置字段：

| 类型 | 配置字段 |
|------|---------|
| `tool_called` / `tool_not_called` | tool_name |
| `tool_sequence` | sequence（逗号分隔） |
| `tool_call_count` | count |
| `tool_arg_match` | tool_name + args(JSON) |
| `text_contains` / `text_not_contains` | text |
| `text_regex` | pattern |
| `is_json` | 无 |
| `latency_max` / `token_max` / `cost_max` | ms / tokens / cost |
| `llm_judge` | criteria + threshold(0-1) |
| `similarity` | expected + threshold |
| `factuality` / `soul_compliance` / `refusal_check` | criteria / threshold |

> v0.1 LLM Judge 为 stub（`judge_not_configured` 默认 pass），真 judge 留后续 change。

## 运行 Dashboard

`/agents/:name/eval/runs/:rid`：

- **顶部摘要**：状态、通过率（环形）、总 Token、总耗时。按钮：取消（运行中）/ 分享 / 导出下拉（JSON / CSV / Markdown 报告）。
- **实时进度**：运行中（pending/running）通过 SSE 订阅 `eval:{rid}:progress` 频道实时更新进度百分比；completed/error 帧自动停止订阅并 refetch 最终数据。
- **执行时间线**：按 test_case 展开，内部按 step 顺序展示用户消息（蓝气泡）→ Assistant 回复（白气泡）→ 工具调用 → 断言结果（✓ 绿 / ✗ 红 / ⚠ 橙）。
- **可视化图表**：工具调用次数柱状图、Token 分布箱线图、LLM Judge 分数条形图（@ant-design/charts）。

## 对比

`/agents/:name/eval/compare?runs=A,B`：自动 POST `/eval/compare` 拿 comparison_id。展示：

- **Diff 表**：pass_rate / total_tokens / duration / tool_accuracy 的 A 值、B 值、Diff、Diff%（方向箭头：pass_rate 上升=绿，tokens/duration 下降=绿）。
- **通过率进度条**：A vs B 并排。
- **用例对齐**：按 test_case index 左右对比，失败标红、缺失标灰。
- **切换建议**：`recommended_to_switch`（B 优于 A）/ `neutral`（持平）/ `not_recommended`（通过率下降明显）。

对比结果缓存 10 分钟，过期需重新对比。

## 模板市场

`/agents/:name/eval/templates`：按 source（builtin / organization / mine）分类 + 搜索。点击「使用此模板」选目标 Agent + 新场景名，调 POST `/api/eval/templates/:tid/use` 创建场景并跳编辑器。

## 错误码

| code | HTTP | 含义 |
|------|------|------|
| `scenario_not_found` | 404 | 场景不存在 |
| `eval_run_not_found` | 404 | 评估运行不存在 |
| `template_not_found` | 404 | 模板不存在 |
| `comparison_not_found` | 404 | 对比结果过期或不存在 |
| `eval_run_already_terminated` | 409 | 运行已终态不可取消 |
| `share_token_invalid` | 401 | 分享 token 无效 |
| `share_token_expired` | 410 | 分享链接已过期 |
| `share_password_required` | 401 | 需要密码访问 |

注意：`eval_runs.status` 用 `completed` 非 `success`（0006 schema CHECK 约束）。
