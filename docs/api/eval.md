# 评估 API (add-eval-system)

所有评估端点挂在 **admin** 进程（JWT 域），端口 8080。`/api/agents/:name/eval/*` 用 `RequireAgentRole` 守卫；`/api/eval/templates` 仅需 JWT；`/share/eval/:token` 公开（无 JWT）。

## 场景 CRUD

| 方法 | 路径 | 角色 | 说明 |
|------|------|:----:|------|
| GET | `/api/agents/:name/eval/scenarios` | read+ | 列表 |
| POST | `/api/agents/:name/eval/scenarios` | write+ | 创建 |
| GET | `/api/agents/:name/eval/scenarios/:sid` | read+ | 详情 |
| PUT | `/api/agents/:name/eval/scenarios/:sid` | write+ | 更新 |
| DELETE | `/api/agents/:name/eval/scenarios/:sid` | write+ | 删除（软删） |
| POST | `/api/agents/:name/eval/scenarios/:sid/duplicate` | write+ | 复制 |

### 创建场景 body

```json
{
  "name": "翻译质量",
  "description": "验证翻译准确性",
  "var_sets": [{"text": "Hello"}, {"text": "World"}],
  "steps": [
    {
      "order": 0,
      "description": "翻译输入",
      "user_message": "翻译: {{text}}",
      "assertions": [
        {"type": "text_contains", "config": {"text": "你好"}},
        {"type": "llm_judge", "config": {"criteria": "翻译准确自然", "threshold": 0.7}}
      ]
    }
  ],
  "eval_config": {}
}
```

校验：name 非空、steps 至少 1 步、每个 assertion.type 在 17 种合法集合内（12 确定性 + 5 LLM）。失败 400 `invalid_var_sets` / `invalid_assertion_type`。

## 模板

| 方法 | 路径 | 角色 | 说明 |
|------|------|:----:|------|
| GET | `/api/eval/templates?category=...` | JWT | 列表（builtin + 自家） |
| POST | `/api/eval/templates` | JWT | 创建 user 模板 |
| POST | `/api/eval/templates/:tid/use` | write+ | 复制模板到 :name agent 的 scenarios |

`/use` body：`{"name": "可选新场景名"}`。复制 template.scenario_json → 新 eval_scenarios 行，template_id 记来源，usage_count+1。

## 评估运行

| 方法 | 路径 | 角色 | 说明 |
|------|------|:----:|------|
| POST | `/api/agents/:name/eval/scenarios/:sid/runs` | write+ | 启动评估 |
| GET | `/api/agents/:name/eval/runs?status=&page=&page_size=` | read+ | 列表 |
| GET | `/api/agents/:name/eval/runs/:rid` | read+ | 详情（含 results + steps） |
| POST | `/api/agents/:name/eval/runs/:rid/cancel` | write+ | 取消 |
| GET | `/api/agents/:name/eval/runs/:rid/events` | read+ | SSE 进度 |
| GET | `/api/agents/:name/eval/runs/:rid/export?format=json\|csv` | read+ | 导出 |
| GET | `/api/agents/:name/eval/runs/:rid/report?format=markdown\|html` | read+ | 报告 |
| POST | `/api/agents/:name/eval/runs/:rid/share` | admin | 创建分享链接 |
| POST | `/api/agents/:name/eval/compare` | read+ | 对比两次 run |
| GET | `/api/agents/:name/eval/compare/:cid` | read+ | 取缓存对比 |

### 启动评估

`POST /scenarios/:sid/runs` → 201 `{eval_run_id}`。服务端事务内：INSERT eval_runs（snapshot_config 快照）+ N 行 eval_run_results（按 var_sets 展开）+ M 行 eval_step_results 占位 + 一行 runs（metadata.eval_run_id 触发 Worker）。Worker 抢到触发 run → Engine.Run 执行。

### SSE 进度

`GET /runs/:rid/events` → `text/event-stream`。订阅 Redis `eval:{rid}:progress`，转发 7 种事件：

```
event: started
data: {"total_test_cases":2,"estimated_duration":2}

event: step_completed
data: {"test_index":0,"step_order":0,"status":"passed","tokens":10,"latency_ms":50}

event: completed
data: {"pass_rate":1,"total_tokens":20,"total_duration_ms":100}
```

- 已终态的 run：从 DB 读结果合成 completed 事件 + 关闭（不订阅 Pub/Sub）。
- 15s 心跳保活。收到 `completed` / `error` 关闭连接。

## 分享

### 创建分享

`POST /runs/:rid/share` body `{"password": "可选"}` → 201：

```json
{"share_token": "abc...43chars", "share_url": "/share/eval/abc...", "expires_at": "2026-07-29T..."}
```

密码非空 → bcrypt 加密存储，`require_password=true`。30 天 TTL。

### 访问分享

`GET /share/eval/:token`（无 JWT）：

- token 不存在 → 401 `share_token_invalid`
- 已过期 → 410 `share_token_expired`
- require_password=true 且无/错 `X-Share-Password` → 401 `share_password_required`
- 成功 → 200 `{run, results, steps}`，异步 access_count+1

## 对比

`POST /compare` body `{"run_id_a":"er-1","run_id_b":"er-2"}` → 200：

```json
{
  "comparison_id": "cmp-xxx",
  "summary": {"pass_rate_diff": 0.05, "total_tokens_diff": -100, ...},
  "suggestion": "recommended_to_switch",
  "test_cases_diff": [{"test_index":0,"status_a":"passed","status_b":"failed",...}]
}
```

`GET /compare/:cid` 取缓存（10 分钟 TTL，过期 404）。

## 错误码

| 错误码 | HTTP | 说明 |
|--------|:----:|------|
| `scenario_not_found` | 404 | 场景不存在 |
| `eval_run_not_found` | 404 | 评估 run 不存在 |
| `invalid_var_sets` | 400 | var_sets/steps 校验失败 |
| `invalid_assertion_type` | 400 | 未知断言类型 |
| `share_token_invalid` | 401 | 分享 token 无效 |
| `share_token_expired` | 410 | 分享链接过期 |
| `share_password_required` | 401 | 需要密码 |
| `eval_run_already_terminated` | 409 | 取消已终态 run |

错误响应 body：`{"error":"<code>","message":"...","trace_id":"..."}`
