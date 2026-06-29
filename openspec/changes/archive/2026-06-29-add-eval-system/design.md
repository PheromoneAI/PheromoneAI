# Design Decisions

## Worker 复用 vs 独立执行

| 方案 | 取舍 |
|------|------|
| 独立 eval Worker | 隔离更好，但代码重复（eino runner / model load / capabilities load）|
| 复用现有 Worker pool | 共享所有基础设施 |

**采纳**：复用。eval engine 通过特殊 metadata.eval_run_id 标记触发，普通 Worker 调度上识别后调 `eval.Engine.Run` 而非默认 Agent runner。

优势：

- eino runner 一份实现
- Worker 心跳 / 取消 / checkpoint 共用
- 缩短开发时间

代价：

- eval run 占用 Worker pool 槽位（评估并发数受限于 Worker concurrency）
- v0.2 若评估流量大可拆独立 worker pool

## var_sets 展开模式

| 模式 | 行为 |
|------|------|
| 笛卡尔积（cross） | 多组变量交叉，N×M 个 test_case |
| 一一对应（zip） | 一组 var_set = 一个 test_case |

**v0.1 采纳**：一一对应（zip）。理由：

- 用户场景明确（"这是一组测试输入"vs"穷举组合"）
- 笛卡尔积容易爆炸
- v0.2 可加 `expand_mode: cross|zip` 配置

## 评估并发

| 设置 | 取舍 |
|------|------|
| 串行 1 个 test_case | 简单但慢 |
| 并行多个 | 快但消耗 LLM quota |

默认 `parallel_test_cases=1`（spec 默认）。用户在 eval_config 中设置 `parallel_test_cases=N`，引擎用 channel buffer N 并发。

注意：并发上限受 Worker 单进程的 LLM 调用并发限制（同 Provider 通常 5-10 并发）。

## 断言执行顺序

每个 step 跑完后：

```
1. tool_called / tool_not_called / tool_sequence / tool_call_count / tool_arg_match
2. text_contains / text_not_contains / text_regex / is_json
3. latency_max / token_max / cost_max
4. llm_judge / similarity / factuality / soul_compliance / refusal_check
```

LLM Judge 最后（慢、贵），前面确定性断言便宜先跑。失败短路：所有断言都跑（不短路），让用户看到所有 fail 维度。

## Judge 模型选择

| 配置 | 行为 |
|------|------|
| eval.judge_model_id 留空 | 用 Agent 自带 model |
| 指定 team_models.id | 用平台 judge model |

平台 judge 通常是 GPT-4 / Claude Opus（最强）。用 Agent 自带的好处是"自我评估"，但同 Provider 可能有自我偏好（如 GPT 给 GPT 输出打高分）。

实际推荐：v0.1 用平台 judge_model_id（如 Claude Opus），由 admin 集中管理避免每 Agent 自带 judge model 浪费 API key。

## SSE 进度独立通道

为何不复用 streambridge 的 `run:{rid}:stream`：

- eval 进度事件类型不同（test_case_started, step_completed 等）
- eval run 的 run_id 是占位 run，事件维度是 eval_run_id
- 独立 Pub/Sub 频道 `eval:{eval_run_id}:progress` 隔离

不持久化（用 Pub/Sub 而非 Stream）：

- 评估进度仅前端实时观察，错过即丢可接受
- 完整结果落 eval_step_results 表，前端可查

## 分享链接安全

| 设计 | 取舍 |
|------|------|
| URL 直接含 token | 简单，链接泄露即失效控制 |
| token + 可选密码 | 增加一层保护 |
| token + IP 白名单 | 更严但配置复杂 |

**v0.1 采纳**：token + 可选密码（spec 已定）。密码 bcrypt 加密存储。

为何 30 天 TTL：

- 评估快照性质（业务回顾通常 1 个月内）
- 30 天后链接失效，鼓励用户重新创建（重新评估）
- 过期 7 天后才物理删除，便于审计

## token 长度

```go
b := make([]byte, 32)
rand.Read(b)
token := base64.URLEncoding.WithPadding(base64.NoPadding).EncodeToString(b)
// 43 字符
```

base64 URL-safe 无填充，43 字符，2^256 强度。

## Mock MCP /reset

评估场景需要确定性：每次跑前重置 MCP 状态（如假数据库）。

```
POST {mock_mcp_url}/reset
```

配置：

```yaml
eval:
  mock_mcp_servers:
    - url: http://mock-mcp-svc:7001
    - url: http://mock-mcp-svc:7002
```

reset 失败不阻塞评估（仅 WARN）。Mock MCP 是评估闭环责任，v0.1 不强制部署。

## 对比聚合算法

```go
diff := {
    pass_rate: rateB - rateA,
    total_tokens: tokensB - tokensA,
    duration_ms: durB - durA,
    tool_accuracy: accB - accA,  // 工具调用正确率（断言通过率维度）
    judge_score_avg: judgeB - judgeA,
}

if rateA - rateB > 0.10 {
    suggestion = "not_recommended"
    reason = "通过率下降超过 10%"
} else if rateB - rateA > 0.05 || tokensB < tokensA*0.9 {
    suggestion = "recommended_to_switch"
} else {
    suggestion = "neutral"
}
```

对比结果不入库（用户查看一次即可），缓存在内存 10 分钟。

## eval_engine 假 Agent

`assistant_id='eval_engine'` 不在 agents 表（避免污染）。Worker 识别此特殊值跳过 Agent 加载，直接调 `eval.Engine.Run`。

或者更稳健方案：用 `runs.metadata_json.eval_run_id` 字段标识：

```go
if metadataJSON.EvalRunID != nil {
    eval.Engine.Run(ctx, *metadataJSON.EvalRunID)
} else {
    runner.Execute(ctx, run)
}
```

**采纳**：第二种。run 仍指向真实 agent_id（保留审计 / 追溯），eval engine 通过 metadata 介入。

## 评估的 Worker 心跳

Engine.Run 长任务（多 test_case 串行可能数分钟），Worker 心跳协程已运行 → 不会被 cronjob 重置。但需要：

- Engine 启动时 Register 到 CancelRegistry（取消支持）
- Engine 在每个 test_case 后检查 ctx.Done()

## SSE 转发后端

Eval SSE 端点（`/api/agents/{name}/eval/runs/{rid}/events`）：

- Gateway 直接 SUBSCRIBE `eval:{rid}:progress`
- 简单转发，不走 streambridge（不需要 Stream / lastEventID 续传）
- 前端 EventSource 拿到 completed 事件后关闭

短期连接（评估通常 < 5 min），不需要心跳保活。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| ginkgo / gomega（测试 DSL） | Go testing + table tests 已够 |
| go-cmp（diff 库） | 简单聚合 diff 手写 |
| go-template / html/template | 标准库已能渲染报告 |
| bcrypt-jwt 一体库 | golang.org/x/crypto/bcrypt 已用 |
