# Design Decisions

## 表创建顺序

按依赖关系：
```
users (无依赖)
  ├── user_identities (FK users)
  ├── teams (created_by 引用 user_id，软引用，不加 FK 避免循环)
  │   ├── team_members (FK users + teams)
  │   └── agent_members (本批先无 FK，待 agents 创建后补)
  └── user_mappings (C端，无 FK)
```

## agent_members 的外键策略

agent_members 表的 `agent_id` 需要引用 `agents.agent_id`，但 agents 表由后续 `add-schema-agents` proposal 创建。三种选择：

**选项 A（采纳）**：本迁移创建 agent_members 但不加 agent_id 外键；后续 schema-agents proposal 通过 `ALTER TABLE agent_members ADD CONSTRAINT fk_agent FOREIGN KEY ...` 补上。

**选项 B**：把 agent_members 拆到 schema-agents proposal。

**选 A 理由**：agent_members 是 RBAC 表，业务归属是"身份层"，逻辑上属于 identity 范畴。延后加 FK 不影响数据完整性（应用层校验 + 后续补约束）。

## CHECK 约束 vs ENUM 类型

PostgreSQL 既支持 CHECK 约束，也支持自定义 ENUM 类型。选 **CHECK**：
- ENUM 修改需要 `ALTER TYPE`，跨节点容易出错
- CHECK 用 VARCHAR + 约束，迁移简单
- 业务代码读 VARCHAR 字符串比 ENUM 更直观

## created_by 不加 FK

`teams.created_by` 引用 user_id 但不加 FK，理由：
- 用户离职可能软删除（暂未实现），FK CASCADE 会误删
- created_by 仅审计字段，宁可 dangling 也不要丢历史
- 后续若用户删除走"匿名化"流程（保留 ID 但置空 PII），FK 反而是负担

## 平台管理员预置策略

预置 `user_id='u_admin'` 但**不**绑定 `user_identities`：
- 平台首次部署后，管理员通过 GitHub OIDC 登录
- 登录流程检测到 `u_admin` 邮箱 / username 匹配某种约定（如配置 `bootstrap_admin_github_subject`），将其 GitHub identity 绑到 `u_admin`
- 之后该用户登录直接复用预置账号

具体绑定逻辑由 `add-oidc-github-login` proposal 实现，本迁移只负责保留账号。

## 软删除标记

`teams.deleted_at` 字段已加，但 `users` 表暂不加（用户软删除策略待定，目前 v0.1 不支持删除用户）。

## 索引设计回顾

| 表 | 索引 | 用途 |
|---|---|---|
| users | PK(user_id) | 主键 |
| user_identities | PK(id), UNIQUE(provider, subject), ix_user_identities_user(user_id) | 登录查找 + 列出用户绑定 |
| user_mappings | PK(id), UNIQUE(source, src_id), UNIQUE(uid, source), ix_uid(uid) | 渠道查找 + 列出用户多源 |
| teams | PK(team_id) | 主键 |
| team_members | PK(team_id, user_id), ix_team_members_user(user_id) | 成员查询 + 用户所属团队 |
| agent_members | PK(agent_id, user_id), ix_agent_members_user(user_id) | 同上 |

## Migration 序号留白

`0001_init` 已用，本迁移为 `0002`。预留 `0003_seed_platform_admin`（种子数据）。后续 schema proposal 占 `0004` 起。

## 测试覆盖

集成测试关键场景：
1. 完整迁移 up 成功
2. 完整迁移 down 成功
3. 唯一约束生效
4. CHECK 约束生效
5. CASCADE 删除生效
6. 平台管理员预置成功

不需要单独测每个 SELECT/INSERT（那是业务测试范围）。
