# Design Decisions

## EvalTab 替换策略

| 方案 | 取舍 |
|------|------|
| EvalTab 内 nested route 嵌入子页 | Tab 内多级路由复杂 |
| EvalTab 直接 redirect 到 scenarios 列表 | 简单，URL 干净 |

**采纳**：redirect。`/agents/{name}/eval` 访问时 useEffect redirect 到 `/agents/{name}/eval/scenarios`。

URL 同步：评估页面在 Agent 详情之外（顶部 ProTabs 不显示），用面包屑保留返回入口。

## 场景编辑器布局

| 方案 | 取舍 |
|------|------|
| 单页全部字段 | 滚动长 |
| 多 Tab 切换 | 上下文丢失 |
| 左右分栏 | 配置快照 + 编辑同时可见 |

**采纳**：左右分栏。

- 左：Agent 配置快照（model / soul / skills），固定不变
- 右：评估场景编辑表单

让用户在编辑场景时知道当前 Agent 配置（如果改了 Agent 模型，场景断言阈值可能需要调整）。

## VarSetTable 动态列

steps_json 中的 `{{var_name}}` 占位符决定 var_sets 的列：

```
steps[0].user_message: "翻译 {{text}}"
steps[1].user_message: "确认 {{text}} 已发送给 {{recipient}}"
→ vars 列：[text, recipient]
```

实现：

- 监听 steps 数组变化，正则提取所有 `{{name}}`
- 去重后作为 VarSetTable 列定义
- 行编辑使用 EditableProTable

## 步骤排序

`StepEditor` 使用 @dnd-kit 拖拽排序：

- 不引入额外重型拖拽库
- 简单 sortable list
- v0.1 可选实现（仅添加/删除/上下移动按钮也能用）

## 断言编辑表单

17 种断言每种字段不同。统一表单 schema：

```typescript
type AssertionSchema = {
  type: AssertionType;
  config: Record<string, any>;  // 类型动态
};
```

`AssertionEditor` 根据 type 渲染对应字段：

- tool_called: ProFormSelect (tool list)
- text_contains: ProFormList (数组)
- llm_judge: ProFormText (criteria) + ProFormDigit (threshold)
- 等

每种类型一个 schema 描述对象，渲染逻辑统一。

## RunDetail 实时 vs 静态

| 状态 | 渲染策略 |
|------|---------|
| pending / running | useEvalProgress 订阅 SSE，实时更新 |
| success / failed / cancelled | GET 一次拿完整数据 |

实现：

```typescript
const { data: run } = useQuery(['eval_run', rid]);
const isLive = run?.status === 'running';
const { events } = useEvalProgress(rid, { enabled: isLive });
```

SSE 完成（end event）自动停止订阅，依靠 useQuery 重新 fetch 拿最终数据。

## 图表库选择

| 库 | 体积 | AntD 适配 |
|----|------|----------|
| @ant-design/charts | 中（按需 200KB+） | 完美 |
| recharts | 中 | 良好 |
| echarts | 大 (500KB+) | 一般 |
| nivo | 大 | 良好 |

**采纳**：@ant-design/charts（spec 已指定）。按需引入：

```typescript
import { Line } from '@ant-design/plots';
```

仅引入用到的 Line / Column / Box / Bar，体积可控。

## DiffTable 显示规则

| Metric | A | B | Diff | Diff % | 图标 |
|--------|---|---|------|--------|------|
| pass_rate | 0.90 | 0.85 | -0.05 | -5.6% | ↓ 红 |
| total_tokens | 12000 | 10000 | -2000 | -16.7% | ↓ 绿 |
| duration_ms | 5000 | 6000 | +1000 | +20% | ↑ 红 |

注意：

- pass_rate 上升=绿，下降=红
- tokens / duration 下降=绿，上升=红
- 颜色按"指标方向"判断

## 切换建议规则

后端返回 `suggestion` 字段，前端 Alert 渲染：

| suggestion | type | 文本 |
|-----------|------|------|
| `recommended_to_switch` | success | "B 优于 A，建议切换" |
| `neutral` | info | "B 与 A 基本持平，无明显优劣" |
| `not_recommended` | warning | "B 比 A 通过率下降明显，不建议切换" |

## 分享页独立 Layout

`/share/eval/:token` 不在 ProLayout 内：

```typescript
// routes.ts
{
  path: '/share/eval/:token',
  component: '@/pages/share/EvalReport',
  layout: false,  // 不渲染外部 ProLayout
}
```

独立简洁页：

- 顶部小 Banner（pheromoneai logo + 「只读报告」）
- 中部 RunDetail Dashboard 复用组件
- 不显示菜单 / 用户头像

## 401 / 410 处理

```typescript
const { data, error } = useQuery(['share', token], () => 
  fetch(`/share/eval/${token}`, { headers: { 'X-Share-Password': password } })
);

if (error?.status === 401) {
  // 弹密码框，输入后重新 fetch
}
if (error?.status === 410) {
  // 显示「报告已过期」+ 「回到主页」按钮
}
```

## 模板市场分类

后端 `eval_templates.scenario_json.category` 字段：

- v0.1 builtin 3 个模板的 category 分别是 `happy-path`, `boundary`, `retry`
- 前端 Tabs 显示 builtin / organization / mine + category 二级筛选

数据少时 Tabs 可省略，直接搜索 + 列表。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| recharts | 选 @ant-design/charts |
| react-window 虚拟滚动 | 数据 < 1000 行不需要 |
| react-pdf | 不做 PDF 导出 |
| jsoneditor | Monaco JSON 已够 |
| react-spring | 不做复杂动画 |
| @dnd-kit | 步骤排序用简单上下按钮替代（v0.2 可加拖拽） |
