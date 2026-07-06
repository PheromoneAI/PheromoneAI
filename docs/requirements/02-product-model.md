# R2. 产品形态：Team-Agent 模型

> 版本：v0.1.0-draft  
> 日期：2026-06-27  
> 状态：设计阶段

## 2.1 定位

pheromoneai 是**多 Agent 协作平台，支持多租户（Team）**。Agent 不是孤立存在的个人工具，而是**组织的共享资产**——它们需要被团队共同维护、在组织内被发现和调用（A2A）。

产品形态参考 GitHub 的 Organization-Repository 模型：

| GitHub | pheromoneai |
|--------|----------|
| Organization | Team |
| Repository | Agent |
| CODEOWNERS | owners[] |
| Org Member | Team Member |
| Repo visibility (Private/Public) | Agent visibility (Private/Public) |

## 2.2 两层模型

```
Team: 内容组
  ├── Agent: 内容工坊     [Private]  owners: [张三(Admin), 李四(Write)]
  ├── Agent: SEO优化      [Private]  owners: [张三(Admin)]
  └── Agent: 翻译官       [Public]   owners: [王五(Admin)]
                              ↑ 技术组的 Agent 也能发现和调用它

Team: 技术组
  ├── Agent: 代码审查     [Private]  owners: [赵六(Admin)]
  └── Agent: 部署助手     [Private]  owners: [赵六(Admin), 钱七(Read)]
```

### 2.2.1 硬约束

- **Agent 必须挂在 Team 下**，不允许「个人 Agent」游离在外
- 创建 Agent 前必须先有 Team
- 平台初始状态至少有一个默认 Team（如「默认团队」），或由管理员创建第一个 Team

### 2.2.2 为什么不做 Workspace

当前支持多租户（Team），如果将来需要服务多家公司，在 Team 之上加一层 Workspace 即可，Team 无需改动，向后兼容。

```
将来扩展:
  Workspace A（公司A）              Workspace B（公司B）
    ├── Team: 内容组                  ├── Team: 产品组
    └── Team: 技术组                  └── Team: 数据组
```

## 2.3 Team 角色（RBAC）

| 角色 | 权限 |
|------|------|
| Owner | 删 Team、改设置、管理所有成员、增删改 Team 下所有 Agent |
| Admin | 管理成员（增删）、增删改 Agent |
| Member | 创建 Agent、查看 Team 下所有 Agent |

**特别规则**：
- Team Owner 对 Team 下所有 Agent 拥有 Admin 权限，无视 Agent 级别的 RBAC
- 创建 Team 的人自动成为 Owner

## 2.4 Agent 角色（RBAC）

Agent 级 RBAC 在 Team 角色基础上叠加，**最终权限 = Team 角色 ∩ Agent 角色**。

| 角色 | 权限 |
|------|------|
| Admin | 改配置、删 Agent、改可见性、管理凭证 |
| Write | 改配置、沙盒测试 |
| Read | 看详情和日志 |

具体权限矩阵：

| 操作 | Admin | Write | Read |
|------|:-----:|:-----:|:----:|
| 查看 Agent 详情 / 日志 | ✅ | ✅ | ✅ |
| 沙盒测试（内嵌聊天） | ✅ | ✅ | ❌ |
| 修改 Agent 配置 | ✅ | ✅ | ❌ |
| 修改可见性 (Private/Public) | ✅ | ❌ | ❌ |
| 管理 API 凭证 (AK/SK/Token) | ✅ | ❌ | ❌ |
| 管理 owners[] 列表 | ✅ | ❌ | ❌ |
| 删除 Agent | ✅ | ❌ | ❌ |

**示例**：
- 李四：Team Member + Agent Write = 可以在沙盒测试这个 Agent，可以改配置，但不能改可见性和凭证
- 钱七：Team Member + Agent Read = 只能看，不能改任何东西
- 张三：Team Owner = 无视 Agent 级 RBAC，对所有 Agent 拥有 Admin 权限

## 2.5 Agent 可见性

| 可见性 | 含义 | A2A 影响 |
|--------|------|----------|
| Private | 仅显式授权的人可见 | 只能被同 Team 内 Agent 发现和调用 |
| Public | 平台内所有 Team 可见 | 所有 Team 的 Agent 都能发现和调用 |

- **默认 Private**：新建 Agent 仅创建者所在 Team 可见
- 变为 Public 后，其他 Team 的 Agent 通过 `discover_agents` 可以发现它，通过 `a2a_call` 可以调用它
- 目前不做跨公司访问，Public = 平台内公开

## 2.6 离职处理

Agent 是 Team 的资产，不是个人资产。`created_by` 仅为审计字段。

| 场景 | 处理方式 |
|------|---------|
| 离职者是 Agent 唯一 owner | Team Admin 重新指派 owner |
| 离职者是 Agent 多 owner 之一 | 从 `owners[]` 移除，其他 owner 继续维护 |
| 离职者是 Team 唯一 Owner | 平台 Admin 介入，指派新 Owner（或解散 Team 迁移 Agent） |
| 离职者是 Team 唯一 Admin | Team Owner 加其他人做 Admin |
| 整个 Team 要解散 | 平台 Admin 把 Agent 批量迁移到其他 Team |

## 2.7 Agent 生命周期

```
创建 (draft)
  │  仅 Team 成员可见，API + 渠道不可用
  │
  ├─ 配置 (draft)
  │  改 SOUL / Skills / Tools / MCP / 模型
  │  沙盒测试
  │
  ├─ 发布 (published)
  │  API 可用，渠道生效，A2A 可发现
  │
  ├─ 停用 (disabled)
  │  API 返回 403，渠道静默忽略，A2A 不可发现
  │
  └─ 归档 (archived)
     只读状态，不能再运行。（将来可选：彻底删除）
```

## 2.8 与设计文档的关系

| 文档 | 受影响的点 |
|------|-----------|
| design/11-agent-platform.md | Agent 归属 Team，增加 visibility、owners[]；created_by 降级为审计字段 |
| design/12-a2a-protocol.md | discover_agents 按 visibility 过滤：private 仅同 Team，public 全平台 |
| design/08-database-schema.md | 新增 teams、team_members、agent_members 表 |
| design/03-oidc-authentication.md | user_id 指向 B 端平台用户，Team 成员通过 user_id 关联 |

## 2.9 将来可选扩展

- **Team 内权限分组**（类似 GitHub Team）：给一群人在多个 Agent 上批量赋权，不用逐个 Agent 加人
- **跨组织 A2A**：加 Workspace 层 + Agent 可见性增加「External」级别
- **Agent 市场**：Public Agent 可以被其他组织发现和订阅
