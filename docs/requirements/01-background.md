# R1. 背景与定位

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 1.1 pheromoneai 是什么

pheromoneai 是一个 **Agent 孵化平台**，让团队可以：

- 创建和管理多个 AI Agent（配置人设、技能、工具、模型）
- 在 Web 沙盒中测试和调试 Agent
- 将 Agent 发布为 API，或接入飞书/钉钉/企微等 IM 渠道
- Agent 之间通过 A2A 协议互相发现和调用
- 评估 Agent 质量（正确性、幻觉、延迟等）

## 1.2 为什么做

内部已有 hermes-agent（基于 deer-flow）作为 Agent 运行时框架，但存在几个问题：

1. **单体架构**：Gateway 和 Agent 执行在同一进程，Pod 重启丢失所有在途任务，无法水平扩展
2. **无组织模型**：Agent 是个人工具，没有 Team/租户概念，离职后 Agent 归属不明
3. **无 Agent 间协作**：Agent 之间不能互相发现和调用，每个 Agent 是信息孤岛
4. **无产品化界面**：缺少 Agent 管理后台、评估面板、监控日志等产品化功能

pheromoneai 借鉴 hermes-agent/deer-flow 的运行时架构经验，引入 CloudWeGo eino 框架（`github.com/cloudwego/eino`），从零开始按产品化标准来建。

## 1.3 参考项目

| 项目 | 借鉴什么 |
|------|---------|
| **Dify** | 产品形态：Workspace → App 的创建-测试-发布-监控工作流 |
| **eino** | 运行时架构：Gateway/Worker 分离、runs 表作为任务队列、Advisory Lock 抢任务 |
| **deepagents** | Agent 框架：SubAgent 机制、A2A 协议设计 |
| **hermes-agent** | 内部已有系统：Agent 运行时架构参考（Gateway/Worker 分离、任务队列模式）
| **eino (CloudWeGo)** | Agent 引擎库（`github.com/cloudwego/eino`）：以 Go 库方式引入，提供 Agent 构建（adk）、Graph 编排（compose）、Checkpoint、Streaming |

## 1.4 技术选型

| 层 | 选择 | 原因 |
|----|------|------|
| 后端语言 | Go | 性能、部署简单（单二进制）、团队技术栈 |
| Agent 框架 | eino | Go 生态最成熟的 Agent 框架，支持 Graph 编排、Checkpoint、Streaming（以 go.mod 库依赖方式引入，非 fork） |
| 前端 | React + TypeScript | 生态成熟、SSE 消费方便 |
| 数据库 | PostgreSQL | 任务队列（Advisory Lock）、JSONB、pgvector |
| 事件总线 | Redis | Stream 持久化 + Pub/Sub 实时推送 |
| 认证 | OIDC (GitHub) | 免去自建用户系统，GitHub 账号即身份 |

## 1.5 核心设计原则

1. **Agent 是组织资产**：Agent 归 Team 所有，不归个人。离职不影响 Agent 存活。
2. **Gateway/Worker 分离**：Gateway 只接入不执行，Worker 只执行不接入。通过 PG 解耦。
3. **先飞书，后其他**：IM 渠道优先搞定飞书，再扩展钉钉/企微。
4. **Go 最佳实践**：标准 Go 项目布局、接口抽象、依赖注入。
