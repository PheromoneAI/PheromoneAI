# pheromoneai 文档 TODO

> 版本：v0.1.0-draft  
> 日期：2026-06-28  
> 状态：跟踪 SDD 开发前需修复的文档问题

## 背景

文档整体已具备进入 SDD（Spec-Driven Development）开发阶段的基础。本 TODO 跟踪在动手编写 SSD（Solution Specification Document）/ 生成代码之前必须先解决的文档缺口和不一致。

---

## 待办事项（按优先级排序）

### 🔴 P0 - 阻塞 SDD 启动

#### Task 1: 补全 `users` + `user_identities` 表完整 DDL
- **严重度**：高
- **影响范围**：认证系统、所有依赖 user_id 的表（teams、agents、memories...）
- **现状**：
  - 需求规格书（`superpowers/specs/2026-06-27-pheromoneai-requirements.md`）明确了 `users` + `user_identities` 两表的多登录方式绑定模型
  - `design/08-database-schema.md` 里写的是旧的 `user_mappings`（C 端用户跨来源身份统一），和需求规格书里的 `user_identities` 设计有出入
  - 两者完整 DDL 都未在设计文档中给出
- **要做的**：
  1. 在 `design/08-database-schema.md` 中新增 `users` 表完整 DDL（含 `is_platform_admin` 字段）
  2. 新增 `user_identities` 表完整 DDL（B 端登录身份绑定）
  3. 厘清 `user_identities`（B 端）与 `user_mappings`（C 端）的边界与关系
  4. 同步更新 `design/03-oidc-authentication.md` 的相关引用
- **状态**：✅ 已完成（2026-06-28）
- **变更内容**：
  - 发现 D3 §3.2.2 早已有完整 `users` + `user_identities` DDL，但 D8 未同步
  - 在 D8 §8.3 新增 §8.3.-1 章节，引入完整 `users` + `user_identities` DDL
  - 修订 D8 §8.2 表清单：按「身份与组织 / Agent 核心 / 运行时 / 平台注册表」重新分组
  - 在 D8 §8.3.8 `user_mappings` 章节增加 B/C 端边界说明
  - 在 D3 §3.4 增加 `user_identities` vs `user_mappings` 职责说明
  - 更新 D8 §8.6.1 迁移顺序，将 users/user_identities 列为第 2 步

#### Task 2: 补全 `runs` 表完整原始 DDL
- **严重度**：中
- **影响范围**：Worker、Gateway、A2A、评估、监控（核心表）
- **现状**：
  - `design/08-database-schema.md` §8.4 只写了 `ALTER TABLE runs ADD COLUMN...`
  - 原始 `runs` 表的完整字段、主键、索引在文档里没有一个集中的地方能看全
- **要做的**：
  1. 在 `design/08-database-schema.md` 中补全 `runs` 表的**完整原始 DDL**（包含基础字段：run_id, thread_id, assistant_id, status, input, output, metadata_json, created_at, updated_at 等）
  2. 集中展示所有索引（`ix_runs_fetch`, `ix_runs_heartbeat` 等）
  3. 同样补全 `threads_meta`、`run_events`、`feedback` 等"现有表（不变）"的完整 DDL
- **状态**：✅ 已完成（2026-06-28）
- **变更内容**：
  - 重构 D8 §8.4 章节：从「只列 ALTER」改为「先给完整 CREATE TABLE，再附迁移 ALTER」
  - 补全 `runs` 表 32 字段 + 7 索引（含 A2A 链、Token 计量、source、uid、started_at/completed_at）
  - 补全 `threads_meta` 完整 DDL（10 字段 + 4 索引）
  - 补全 `run_events` 完整 DDL（事件审计表）
  - 补全 `feedback` 完整 DDL（用户评分表）
  - 保留 §8.4.5 hermes-agent → pheromoneai 增量 ALTER 脚本（用于线上升级）
  - 明确 eino 管理的 `checkpoints` 等表不由 pheromoneai 维护 DDL

#### Task 3: 补充 API 限流配额设计
- **严重度**：中
- **影响范围**：Gateway 中间件、Worker 配额检查、Agent 配置
- **现状**：
  - 需求规格书 MVP 明确包含「API 限流配额（总 Token / 每用户每日 / 每用户每小时 / RPM）」
  - 没有任何设计文档覆盖它（无 DDL、无接口、无 Worker 集成方式）
- **要做的**：
  1. 新增 `design/17-rate-limit-quota.md`（或合并入 D11）
  2. 设计 `agent_quotas` 表（每 Agent 的配额配置）
  3. 设计 `agent_usage_counters` 表或 Redis 计数器方案（运行时计数）
  4. 描述 Gateway 限流中间件位置、Worker Token 消耗回写流程
  5. 限流触发后的错误响应格式
- **状态**：✅ 已完成（2026-06-28）
- **变更内容**：
  - 新建 `design/17-rate-limit-quota.md`（11 节）
  - 设计 `agent_quotas` 配置表（4 个限流维度 + soft_limit 开关）
  - 计数走 Redis：Token / 日/时/RPM 各自的 key 模板与 TTL
  - Gateway 中间件 + Worker Token 预占核账机制
  - 429 响应规范（含 X-RateLimit-* 头）
  - 5 个监控指标 + 配额管理 API 5 个端点
  - 前端集成位置（Agent 详情页设置 Tab）
  - 在 D8 §8.2 表清单加入 `agent_quotas`
  - 在 README 文档结构和 MVP 矩阵更新 D17

---

### 🟡 P1 - 启动前需明确

#### Task 4: 清理 `requirements/03-evaluation.md` 中的伪代码污染
- **严重度**：中
- **影响范围**：评估面板模块的 SDD 生成质量
- **现状**：
  - R3 文档从约第 820 行起，混入了一大段语法混乱的伪代码（Python/Go 语法混杂、`func` 写在 Python 风格里、`// from ... // import ...` 混合注释）
  - 这段代码无法直接使用，会污染 SDD 工具生成代码
- **要做的**：
  1. 删除或重写第 820-1000 行附近的伪代码段
  2. 用伪代码或文字描述替代（与 D2 中 Go 工程结构保持一致）
  3. 或者保留逻辑流程，但用纯 Go 语法重写关键函数
- **状态**：✅ 已完成（2026-06-28）
- **变更内容**：
  - 实际污染范围比预估更严重：行 845-1390 共 546 行都是污染（伪代码 + 整个 §3.6/3.7/3.8/3.9/3.10/3.11/3.12.1 的重复副本）
  - 删除 845-1390 的污染段，文件 1840 → 1294 行
  - 删除第二份重复的 §3.12.1（行 845-864），最终 1294 → 1274 行
  - 验证：12 个二级标题（§3.1-3.12 全齐），无 `// from` / `// import` / `func _xx(self,` 等污染标记残留
  - §3.6 后端架构、§3.7 集成、§3.8 分享、§3.10 实施清单等保留的版本均为原版正确内容（Go 语法 + 文字描述）

#### Task 5: 补全 `eval_test_cases` + `eval_steps` 表 DDL
- **严重度**：低
- **影响范围**：评估面板模块
- **现状**：
  - R3 §3.2.1 表清单里列了 8 张评估表
  - §3.2.3 DDL 只给出了 5 张（`eval_templates` / `eval_scenarios` / `eval_runs` / `eval_run_results` / `eval_step_results`）
  - `eval_test_cases` + `eval_steps` + `eval_assertions` 三张表的 DDL 未给出
- **要做的**：
  1. 决策：是用独立表还是 JSONB 字段（当前 `eval_scenarios.steps_json` + `var_sets` 已经是 JSONB 方案，可能不需要独立表）
  2. 如果保留表清单中的三张表 → 补 DDL
  3. 如果走 JSONB 方案 → 修订 §3.2.1 表清单，删除不存在的表
- **状态**：✅ 已完成（2026-06-28）
- **变更内容**：
  - 决策：走 JSONB 方案（与现有 `steps_json` / `var_sets` 一致）
  - 修订 R3 §3.2.1 表清单：删除 `eval_test_cases` / `eval_steps` / `eval_assertions` 三张表，加入解释说明
  - 修订 §3.2.2 表关系图：明确 JSONB 内嵌结构
  - 顺手补全 §3.2.3 中缺失的 `eval_share_links` 表 DDL（之前 §3.8 引用了但没定义）

#### Task 6: 明确 MVP v0.1 范围 vs 设计文档的边界
- **严重度**：低-中
- **影响范围**：开发优先级、SDD 范围控制
- **现状**：
  - 需求规格书 MVP 写了「IM 渠道（飞书/钉钉/企微）defer」
  - 但 `design/15-channel-integration.md` 已经详细设计了飞书渠道
  - `design/11-agent-platform.md` 包含渠道配置的 API
  - 不清楚哪些是 v0.1 必做、哪些是 v0.2 占位
- **要做的**：
  1. 在 `docs/README.md` 增加一个 "MVP v0.1 范围矩阵" 表格
  2. 列出每个设计文档的实施状态：v0.1 / v0.2 / 占位
  3. 或在每个 design/*.md 文档头部加 "实施版本" 字段
- **状态**：✅ 已完成（2026-06-28，在 README.md 新增 MVP 范围矩阵表）

---

### 🟢 P2 - 改进项（可在开发中补）

#### Task 7: 统一文档引用编号
- **严重度**：低
- **现状**：
  - D8 文档里有引用 "详见 06-database-schema.md" 但实际就是 D8 本身（旧编号没改）
  - "详见 13-a2a-protocol.md" 实际是 D12
- **要做的**：全文档搜索旧编号引用并修正
- **状态**：✅ 已完成（2026-06-28，共修正 4 处：D8×2、D13×1、D11×1）

#### Task 8: 补全 `docs/README.md` 的「待写」标记
- **严重度**：低
- **现状**：
  - README 标记了「14-monitoring-logging.md（待写）」「15-channel-integration.md（待写）」「16-frontend-architecture.md（待写）」
  - 但实际这三个文档都已经存在且完整
- **要做的**：更新 README，移除「待写」标记
- **状态**：✅ 已完成（2026-06-28）

---

## 执行计划

按顺序逐项推进，每完成一项更新本文档的状态标记：
- ⬜ 待办
- 🟦 进行中
- ✅ 已完成

**实际执行顺序**：Task 8 → Task 7 → Task 6 → Task 1 → Task 2 → Task 3 → Task 5 → Task 4 ✅ **全部完成**

理由：先做轻量整理（Task 6/7/8），再做核心 DDL 补全（Task 1/2/3），最后处理评估模块细节（Task 4/5）。这样能尽快让文档可读性恢复，再进入实质性补全。

---

## 完成总结（2026-06-28）

所有 8 项任务已完成，文档已满足 SDD 启动条件：

| Task | 标题 | 关键产出 |
|------|------|---------|
| 8 | 清理 README「待写」标记 | 移除 3 处过期标记 |
| 7 | 统一文档引用编号 | 修正 4 处旧编号引用 |
| 6 | MVP v0.1 范围矩阵 | README 新增 17 行设计文档实施版本表 |
| 1 | users + user_identities DDL | D8 §8.3.-1 新增完整 DDL，D3 §3.4 增加 B/C 端边界 |
| 2 | runs 表完整 DDL | D8 §8.4 重构，含 runs(32 字段+7 索引) / threads_meta / run_events / feedback 完整 CREATE TABLE |
| 3 | API 限流配额 | 新建 D17（11 节，含 agent_quotas 表 + Redis 计数器 + Gateway 中间件 + 5 API） |
| 5 | eval 表清单收敛 | R3 §3.2.1 删除 3 张早期草稿表，§3.2.3 补 eval_share_links DDL |
| 4 | R3 伪代码污染清理 | 删除 546 行污染段 + 20 行重复段，文件 1840 → 1274 行 |

**下一步**：可以开始 SDD（Spec-Driven Development），按 `README.md` MVP 范围矩阵的 v0.1 范围生成实现。

---

## 变更记录

| 日期 | 变更 |
|------|------|
| 2026-06-28 | 初始化 TODO 列表，识别 8 项问题 |
| 2026-06-28 | 全部 8 项任务完成；文档具备进入 SDD 开发的条件 |
