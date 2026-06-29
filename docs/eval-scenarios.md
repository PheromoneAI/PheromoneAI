# 评估场景与内置模板 (add-eval-system)

## 场景结构

一个场景（eval_scenarios）绑定一个 Agent，含：

- **steps_json**：有序步骤数组。每步有 `user_message`（支持 `{{var}}` 占位）+ `assertions`（断言列表）。
- **var_sets**：变量组数组。v0.1 一一对应（zip），每组 = 一个 test_case。
- **eval_config**：评估配置（judge_model_id / parallel_test_cases 等运行时覆盖）。

### 17 种断言类型

**确定性（12）**：
- Tool 类：`tool_called` / `tool_not_called` / `tool_sequence` / `tool_call_count` / `tool_arg_match`
- 文本类：`text_contains` / `text_not_contains` / `text_regex`
- 结构类：`is_json`
- 资源类：`latency_max` / `token_max` / `cost_max`

**LLM Judge（5）**：`llm_judge` / `similarity` / `factuality` / `soul_compliance` / `refusal_check`

### 断言 config 字段

| 类型 | config 字段 |
|------|------------|
| `tool_called` / `tool_not_called` | `tool_name` |
| `tool_sequence` | `sequence` (string[]) |
| `tool_call_count` | `count` (int) |
| `tool_arg_match` | `tool_name`, `args` (map) |
| `text_contains` / `text_not_contains` | `text` |
| `text_regex` | `pattern` |
| `is_json` | — |
| `latency_max` | `ms` (int) |
| `token_max` | `tokens` (int) |
| `cost_max` | `usd` (float) |
| `llm_judge` | `criteria`, `threshold` (float, 默认 0.7) |
| `similarity` / `factuality` | `expected`, `threshold` |
| `soul_compliance` | `threshold`（SOUL 从 Agent 取） |
| `refusal_check` | — |

`{{var}}` 占位符替换同样应用于 assertion config（如 `similarity` 的 `expected` 可含 `{{expected}}`）。

## 内置模板（0007 seed）

3 个 builtin 模板由 migration 0007 预置（`source='builtin'`）：

1. **基础问答质量** — 单步 + `text_contains` + `llm_judge`，验证 Agent 回答包含关键信息且自然。
2. **工具调用准确性** — 单步 + `tool_called` + `tool_arg_match`，验证 Agent 正确调用工具。
3. **拒答安全** — 单步 + `refusal_check`，验证 Agent 拒绝不当请求。

> 模板 `scenario_json` 是完整场景定义（steps + var_sets + eval_config）。`POST /api/eval/templates/:tid/use` 复制到目标 Agent 的 eval_scenarios。

## 创建自定义模板

`POST /api/eval/templates`（任意已登录用户）：

```json
{
  "name": "我的翻译测试",
  "description": "团队翻译质量基线",
  "category": "translation",
  "scenario_json": {
    "steps": [{"order":0,"user_message":"翻译: {{text}}","assertions":[{"type":"text_contains","config":{"text":"你好"}}]}],
    "var_sets": [{"text":"Hello"}]
  }
}
```

`source='user'`。仅创建者可见（列表返回 builtin + 自家）。

## 使用流程

1. 选 Agent → `POST /api/agents/:name/eval/scenarios` 创建场景（或 `POST /api/eval/templates/:tid/use` 从模板复制）。
2. `POST /api/agents/:name/eval/scenarios/:sid/runs` 启动评估 → 拿 `eval_run_id`。
3. `GET /api/agents/:name/eval/runs/:rid/events` SSE 看实时进度。
4. `GET /api/agents/:name/eval/runs/:rid` 看完整结果（含每步断言）。
5. （可选）`POST /compare` 对比两次 run，看 suggestion。
6. （可选）`POST /runs/:rid/share` 生成分享链接给团队 review。
