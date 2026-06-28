# Design Decisions

## team_id 生成策略

| 方案 | 优劣 |
|------|------|
| UUID v4 | 全局唯一，36 字符过长 |
| `team-` + nanoid(8) | 友好 URL，长度 13，碰撞极低（约 2.8 万亿组合） |
| 数字自增 | 易被枚举、暴露规模 |

**采纳**：`team-{nanoid(8)}`，与 `agent-{nanoid(8)}` 风格一致。

## 创建 Team 的事务边界

`CreateTeam` 必须事务内同时写 `teams` + `team_members(owner)`：

```sql
BEGIN;
INSERT INTO teams (team_id, ...) VALUES ($1, ...);
INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'owner');
COMMIT;
```

任一步失败回滚，避免出现"有 Team 没 Owner"的孤立行。

## Owner 唯一性保护

唯一 Owner 离职是 `team-rbac` spec 明确的场景。我们提供两条路径：

1. 普通路径：Owner 自己改其他 Owner 之前必须先把别人提升为 Owner。`PATCH /members/{uid}` 在降级最后一个 Owner 时 409。
2. 兜底路径：当 Owner 已离职无法操作时，平台 Admin 调用 `POST /api/admin/teams/{tid}/owner` 直接指派。

不实现"Owner 强制下放给其他 Admin"自动流转（业务复杂、容易误操作）。

## Team 删除策略

| 方案 | 取舍 |
|------|------|
| 硬删除 + CASCADE | 误删无法恢复 |
| 立即软删除 + 后台 30 天清理 | 与 `agents.deleted_at` 一致 |
| 强制要求先迁移 Agent | 操作链长，但保证数据一致 |

**采纳**：要求先把 Team 下所有 Agent 软删或迁移走（否则 409）。删除 Team 仅置 `deleted_at`，30 天后由 cronjob 物理清理（`team_members` 通过 CASCADE 自动清）。这样既避免误删，又给 ops 留 30 天反悔窗口。

注意：`team_members` 表外键是 `ON DELETE CASCADE`，物理删除 Team 时自动清。

## RBAC 缓存失效时机

成员变更后必须立即调 `rbac.Invalidate(team_id, user_id)`，原因：

| 不失效 | 风险 |
|--------|------|
| 刚被踢的用户 30s 内仍能操作 | 越权窗口 |
| 刚升为 Owner 的用户 30s 内不能改设置 | UX 差 |

实现上，handler 完成 DB 写入后同步调用 RBAC 实例的 `Invalidate`。`Invalidate` 是 in-memory LRU 操作，无网络开销。

未来若 Gateway 多实例，需用 Redis Pub/Sub 广播失效消息——本 proposal 暂不实现，先用「单实例 + 30s TTL」兜底（多实例上线时一并加）。

## Onboarding 设计

不复用 `GET /api/teams`（返回数组判断长度）的原因：

- 端点语义更明确，便于前端基于 `suggestion` 字段做引导逻辑
- 未来可加 `pending_invitations` 字段，不破坏 `/api/teams` 简洁性

返回 `suggestion` 而非前端硬编码逻辑：把"未来如何引导新用户"的决策权留在后端，前端纯展示。

## admin/teams 端点的隔离

平台 Admin 跨 Team 视图不复用 `GET /api/teams`，原因：

- 路径区分 `/api/teams` （我的）vs `/api/admin/teams`（全平台），权限语义清晰
- 减少 `if is_platform_admin then list_all else list_mine` 分支
- 便于审计：访问 `/api/admin/*` 的请求都写审计日志

## 角色变更与权限缩短的时间窗

| 事件 | 缩短窗口 |
|------|---------|
| 把用户 role 从 admin 降到 member | 调 `rbac.Invalidate(team_id, user_id)` 后立刻生效 |
| 删除用户 | 同上 |
| 改 `users.is_platform_admin = false` | LRU 不缓存此字段（由 AuthMiddleware 每次查），重启或下次 token 刷新生效 |

注：`is_platform_admin` 在 JWT 签发时打入 token，token 有效期内（24h）不会立即生效——这是已知 trade-off（v0.1 接受），日后接 refresh token 时一并解决。

## Avatar 字段策略

| 方案 | 取舍 |
|------|------|
| 仅外链 URL（v0.1） | 简单，要求用户已有图床 |
| 内置上传到 S3/MinIO | 需要前端文件上传 + 后端预签名 URL，开发量大 |

**采纳**：v0.1 仅接受 URL 字符串，最多 512 字符；前端字段可选；OIDC 登录已能从 GitHub 拿到默认头像，Team 头像优先级低。文件上传留到前端 proposal（`add-web-auth-and-team-pages`）评估。

## 是否暴露 Team 内 Agent 数

`TeamResponse` 含 `agent_count`：

- 列表展示需要（卡片显示「12 Agents」）
- 一次 JOIN COUNT 开销小（Team 总量预期 < 1000）
- 删除前校验也用此值

不做：实时计数缓存（无必要）、按状态分组（详情页再查）。

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| go-playground/validator | DTO 简单（< 5 字段），手写校验更轻量 |
| 邀请链接库 | v0.2 才有邀请流，避免提前设计 |
| 头像处理库（imaging 等） | 不做服务端处理 |
