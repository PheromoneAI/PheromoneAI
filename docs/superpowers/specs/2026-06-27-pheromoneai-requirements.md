# pheromoneai v0.1 需求规格书

> 日期：2026-06-27  
> 状态：已确认  
> 基于：brainstorming 逐段确认

## 1. 项目定义

pheromoneai 是单公司内的 **Agent 孵化平台**，采用类 GitHub 的 Team → Agent 两层模型。

**技术栈**：Go (后端/Gateway/Worker) + eino (Agent 框架) + React/TypeScript (前端) + PostgreSQL + Redis  
**认证**：OIDC (GitHub 优先，后续扩展手机号等)  
**参考**：Dify (产品形态)、deer-flow (运行时架构)、deepagents/hermes-agent (Agent 框架)

## 2. MVP v0.1 范围

### 做

- 多 Team + RBAC（Team/Agent 双层）
- Agent CRUD + 全配置（SOUL/Skill/MCP/Tool Group/模型）
- Team 级模型管理（API Key 加密存储）
- Web 沙盒测试（聊天 + 思考步骤 + 工具调用可见）
- Agent 发布（校验 → 自动生成 AK/SK + Bearer Token + API 端点）
- A2A Agent 间发现与调用（同步 + 异步）
- 评估面板（多轮场景、断言、LLM Judge、幻觉检测、换 prompt/模型对比）
- 监控（Prometheus + Grafana + Loki）+ 告警
- 日志（Agent 详情页「日志」Tab）
- 完整记忆系统（eino checkpoint + 跨会话记忆提取 + pgvector 向量检索）
- OIDC GitHub 登录（后续扩展手机号等）
- 平台管理员（DB 内置，用户实体，支持多登录方式绑定）
- Agent 复制（同 Team 内，复制配置不含记忆和凭证）
- Agent 导入导出（JSON 格式）
- API 限流配额（总 Token / 每用户每日 / 每用户每小时 / RPM）
- 错误处理中间件链 + Agent 可配备用模型
- Agent 删除（软删除 → 可恢复 → 定时清理，参考 GitLab project）

### 不做（defer）

- IM 渠道（飞书/钉钉/企微）—— 后续按 deer-flow 模式内嵌 Gateway
- Agent 版本管理
- 跨 Team Agent 复制
- 跨公司 A2A / Workspace 多租户

## 3. 用户模型与 RBAC

### 用户身份

```
用户表 (users)
  user_id → 统一用户标识
  is_platform_admin → 平台管理员标记

身份绑定表 (user_identities)
  user_id → provider + subject
  支持多登录方式绑定同一用户:
    user_id: "u_admin"  →  github: "zhangsan"
    user_id: "u_admin"  →  phone:  "13800138000"
```

平台管理员：`users` 表预置一条 `is_platform_admin = true` 的记录，初始通过 GitHub OIDC 绑定身份。

### 平台启动流程

```
首次部署 → DB 含平台管理员预置记录
  │
用户访问 → GitHub OIDC 登录 → 匹配/创建用户记录
  │
  ├─ 首次登录（无 Team 归属）→ 提示「创建 Team」或「加入已有 Team」
  │   ├─ 创建 Team → 成为 Team Owner
  │   └─ 加入 Team → 需 Team Admin/Owner 邀请
  │
  └─ 已有 Team 归属 → 进入 Agent 列表
```

### 角色权限矩阵

**平台级：**

| 角色 | 权限 |
|------|------|
| 平台 Admin | 查看/管理所有 Team、全局模型注册表、全局 Skill/MCP 注册表、系统配置 |

**Team 级：**

| 角色 | 权限 |
|------|------|
| Owner | 删除 Team、管理所有成员、增删改所有 Agent、管理 Team 模型池 |
| Admin | 管理成员（增删）、增删改 Agent |
| Member | 创建 Agent、查看 Team 下所有 Agent |

**Agent 级（叠加在 Team 角色上）：**

| 角色 | 权限 |
|------|------|
| Admin | 改配置、删除 Agent、改可见性、管理凭证、管理 owners[] |
| Write | 改配置、沙盒测试 |
| Read | 查看详情和日志 |

权限规则：
- Team Owner 无视 Agent 级限制，对所有 Team 下 Agent 拥有 Admin 权限
- 最终权限 = Team 角色 ∩ Agent 角色
- 创建 Team 的人自动成为 Team Owner
- 任何人都可创建 Team
- Agent 是 Team 资产，`created_by` 仅为审计字段

### 离职处理

离职者从 `team_members` 和 `agent_members` 移除。Agent 的 `owners[]` 重新指派。

## 4. Agent 生命周期与配置

### 生命周期状态

```
draft → published → disabled → archived → deleted(软删除 → 定时清理)
```

**各状态行为：**

| 状态 | 可见 | API | A2A | 备注 |
|------|:----:|:---:|:---:|------|
| draft | 仅 Team 成员 | ❌ | ❌ | 配置中 |
| published | 按 visibility | ✅ | ✅ | 正常服务 |
| disabled | 按 visibility | 403 | ❌ | 已停用 |
| archived | 只读 | ❌ | ❌ | 可恢复为 draft |

### 最简创建

名字 + SOUL + 可见性 即可保存为 draft。其他配置（模型/Skill/MCP/Tool Group/渠道）均为可选。

### 完整配置项

| 配置项 | 必填 | 说明 |
|--------|:----:|------|
| 名字 | ✅ | Team 内唯一 |
| SOUL | ✅ | Markdown 文本 |
| 可见性 | ✅ | Private（仅同 Team）/ Public（全平台） |
| 模型 | — | 从 Team 模型池选择，默认用 Team 默认模型 |
| 备用模型 | — | 主模型连续失败 N 次后自动切换 |
| Tool Groups | — | null=全部, [] = 无, ["web"] = 指定 |
| Skills | — | 从全局 Skill 注册表选择 |
| MCP Servers | — | 从全局 MCP 注册表选择 |
| 子 Agent | — | 是否启用 task() 并发 |
| 限流配额 | — | Token 总量/每用户等 |
| extra_config | — | 扩展 JSON（温度、max_tokens 等） |

### 能力加载逻辑

```
Worker 加载 Agent:
  tool_groups:  null → 全局默认, [] → 无, ["a"] → 指定
  skills:       null → 全局默认, [] → 无, ["a"] → 指定
  mcp_servers:  null → 全局默认, [] → 无, ["a"] → 指定
```

### 发布动作

1. 校验 SOUL 非空 + 模型配置完整性
2. 生成 AK/SK 对（SK 仅展示一次，加密存储）
3. 生成默认 Bearer Token
4. 暴露 `/api/v1/agents/{id}/*` 外部 API 端点
5. 状态 → published，A2A 可发现

### 复制

- 同 Team 内复制配置（SOUL/Skill/MCP/Tool Group/模型选择）
- 不复制：记忆、历史 runs、API 凭证
- 复制后状态：draft

### 导入导出

- 格式：JSON（完整 Agent 配置，Skill 引用保留为 skill_id）
- 导入后状态：draft
- 跨 Team 导入需目标 Team 有对应 Skill 和 MCP Server

### 删除

参考 GitLab project：标记删除 → 保留数据 N 天（可恢复）→ 超时后彻底清理（runs 历史、记忆、凭证、文件）

## 5. 模型管理

- Team 级模型池：Team Admin 添加模型（Provider + API Key + Base URL + 默认参数）
- API Key AES-256-GCM 加密存储，日志脱敏
- Agent 创建时从 Team 模型池下拉选择
- 备用模型：Agent 可指定一个备选，主模型连续失败后自动切换
- 配额：按模型配置 RPM/TPM 上限

## 6. A2A 协议

### 发现

- `discover_agents(skill, keyword)` 工具
- 范围：同 Team 所有 Agent（含 Private）+ 其他 Team 的 Public Agent
- 返回 Agent Card（脱敏，不含密钥）

### 调用

| 模式 | 场景 | 行为 |
|------|------|------|
| 同步 wait=true | 翻译、摘要等短任务 | 阻塞等待，默认 300s 超时 |
| 异步 wait=false | 审核、长文档处理 | 立即返回 task_id，完成后 external_event 回调 |

### Session

- 同一任务多次调用共享 session_id
- 通过 eino checkpoint 保持上下文
- 30 天未使用自动清理

### 安全

- 内部调用：service token + visibility 检查（private 限同 Team）
- 外部调用：AK/SK 或 Bearer Token，不经过 discover_agents

## 7. API 与限流

### API 分层

| 类别 | 路径前缀 | 认证 | 用途 |
|------|---------|------|------|
| 内部 API | `/api/*` | JWT (OIDC) | Web 前端 |
| 外部 API | `/api/v1/agents/{id}/*` | AK/SK 或 Bearer | 外部系统调用 |
| A2A | `/a2a/*` | Service Token (内部) 或 AK/SK (外部) | Agent 间调用 |

### API 凭证

- **AK/SK**：HMAC-SHA256 签名，SK 加密存储，支持重置
- **Bearer Token**：`agt-xxxx` 前缀，支持创建多个分别吊销

### 限流维度

| 维度 | 超限返回 |
|------|---------|
| Agent 每日总 Token | 429 |
| 每用户每日 Token | 429 |
| 每用户每小时 Token | 429 |
| 每分钟请求数 (RPM) | 429 |

## 8. 错误处理

中间件链（按顺序）：

| 顺序 | 中间件 | 行为 |
|:----:|--------|------|
| 1 | LLM 错误处理 | 自动重试 1 次 → 仍失败则切备用模型 |
| 2 | 工具错误处理 | 工具异常 → 转为 ToolMessage 错误给 Agent，Agent 自行决策 |
| 3 | MCP 错误处理 | MCP 不可达 → 返回错误，Agent 可跳过或降级 |
| 4 | 超时处理 | Run 超时 → 标记 timeout，停止执行 |
| 5 | CronJob 巡检 | 每分钟扫 RUNNING 无心跳任务 → 重置 PENDING |

具体实现依赖 eino 中间件机制。

## 9. 沙盒测试

Agent 详情页「测试」Tab：
- Web 聊天窗口，支持多轮对话
- 实时展示：回复内容（打字机效果）+ 思考步骤 + 工具调用 + 工具结果
- 支持重置（新 Thread）
- 测试对话不影响生产统计

## 10. 记忆系统

- **会话内**：eino checkpoint 自动持久化，同一 Thread 内共享上下文
- **跨会话**：MemoryMiddleware → Redis Sorted Set 防抖队列 → LLM 提取事实/上下文 → pgvector 向量化存储
- **检索**：Context 全量加载（6 条）+ Facts 混合检索（关键词 + 向量 + RRF 融合）→ Top-10
- **去重**：LLM 提取时主动去重 + 向量相似度兜底（CronJob, 阈值 0.95）+ content_md5 精确去重

## 11. 评估面板

- **场景管理**：多轮对话步骤 + 变量矩阵 + 断言规则
- **模板**：平台预置 + 用户自定义
- **断言**：确定性（tool_called, text_contains, latency_max 等）+ LLM 辅助（llm_judge, soul_compliance, factuality）
- **幻觉检测**：factuality 断言 + refusal_check 边界测试
- **对比**：改 prompt 前后 / 换模型前后
- **执行**：Worker 执行，SSE 实时进度
- **导出**：JSON/CSV/Markdown/HTML + 只读分享链接

## 12. 监控与日志

### 监控栈

Prometheus → Grafana → Loki

### 指标

**Gateway**：HTTP 请求量/延迟/错误率、runs 创建量、SSE 连接数  
**Worker**：任务执行量/耗时/成功率、并发数、LLM Token 消耗、LLM 延迟/错误率

### 告警

| 告警 | 条件 | 级别 |
|------|------|:--:|
| Worker 心跳超时 | 30s 无心跳 | P1 |
| PENDING 堆积 | >100 超过 1min | P2 |
| LLM 错误率过高 | >10% 最近 5min | P2 |

### Agent 日志

Agent 详情页「日志」Tab：每次 Run 的状态/耗时/Token/错误，支持时间范围和状态筛选。

## 13. 前端架构

- React 18 + TypeScript + Vite
- 路由：`/teams` → `/teams/:tid/agents` → `/agents/:name` (多 Tab)
- SSE 消费：EventSource API + 自动重连
- 状态管理：Zustand (客户端) + TanStack Query (服务端)
- 参考 Dify 设计风格

## 14. 后端架构

- **项目布局**：Go 标准布局（`cmd/` + `internal/` + `pkg/`）
- **Gateway**：Go + gin/echo，无状态，JWT 鉴权，SSE 出口
- **Worker**：Go + eino，goroutine 并发池，Advisory Lock 抢任务
- **解耦**：Gateway ↔ Worker 通过 PostgreSQL (任务分发) + Redis (事件推送) 解耦

## 15. 变更记录

| 日期 | 变更 |
|------|------|
| 2026-06-27 | v0.1 需求规格初始版本，基于 brainstorming 逐段确认 |
