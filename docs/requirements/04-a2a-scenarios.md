# R4. A2A 场景需求

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 4.1 Agent 间协作场景

pheromoneai 上的 Agent 不是孤立运行的。核心场景：

### 场景一：发现专业能力

```
Agent "内容工坊" 收到任务: "翻译并审核这篇产品介绍"

  1. 发现自己没有翻译和审核能力
  2. discover_agents(skill="translation") → 找到 "翻译官"
  3. discover_agents(skill="audit")       → 找到 "合规审核"
  4. a2a_call("翻译官") + a2a_call("合规审核") 并行调用
  5. 拿到两个结果 → 汇总 → 返回用户
```

### 场景二：多轮迭代协作

```
Agent "内容工坊" 和 Agent "翻译官" 多轮交互:

  run-1: a2a_call("翻译官", "翻译产品介绍", session="trans-001")
  run-2: a2a_call("翻译官", "改成正式语气", session="trans-001")
         ↑ 翻译官从 checkpoint 加载上次翻译，基于它调整
  run-3: a2a_call("翻译官", "industry 改成 sector", session="trans-001")
         ↑ 继续在已有译文上修改
```

### 场景三：异步长任务

```
Agent "内容工坊" 提交审核任务:

  1. a2a_call("审核官", "审核800页文档", wait=false)
     → 立即返回 task_id
  2. Agent 告诉用户: "审核已提交，完成后通知您"
  3. 几分钟后审核完成 → external_event 回调
  4. Agent: "审核完成，通过率98%"
```

## 4.2 可见性需求

| 场景 | 可见性规则 |
|------|-----------|
| 同 Team Agent 互相调用 | 默认允许（Private 可见） |
| 跨 Team 调用公共 Agent | 仅 Public Agent 可被发现 |
| 不应存在的场景 | 跨 Team 调用 Private Agent |

## 4.3 非功能需求

| 需求 | 目标 |
|------|------|
| 同步调用延迟 | < 额外 200ms (不含 Agent B 执行时间) |
| 异步回调延迟 | < 5s (Agent B 完成后到 Agent A 收到通知) |
| Session 上下文保留 | 30 天未使用自动清理 |
| A2A 超时 | 默认 300s，可配 |
