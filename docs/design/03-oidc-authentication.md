# D3. OIDC 认证与身份映射

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 3.1 认证体系概览

pheromoneai 有两类身份：

| 类型 | 认证方式 | 用途 |
|------|---------|------|
| **B 端平台用户** | OIDC (GitHub) | Web 登录、管理 Team/Agent |
| **C 端终端用户** | 来源映射 (飞书/钉钉/企微 user_id → uid) | Agent 通过 IM 渠道服务的人 |

## 3.2 B 端：OIDC 登录

### 3.2.1 流程

```
1. 用户访问 pheromoneai Web → 点击「GitHub 登录」
2. 重定向到 GitHub OAuth: https://github.com/login/oauth/authorize?client_id=...&redirect_uri=...
3. 用户授权 → GitHub 回调 pheromoneai: /api/auth/callback?code=...
4. Gateway 用 code 换 access_token → 获取用户信息 (github_id, login, email)
5. Gateway 签发 JWT (sub=user_id, exp=24h)
6. 前端存储 JWT → 后续请求带 Authorization: Bearer <jwt>
```

### 3.2.2 用户表

pheromoneai B 端用户采用**双表设计**：主表存业务身份，身份绑定表支持同一用户绑定多个登录来源（GitHub、手机号、LDAP 等）。

```sql
-- 用户主表（业务身份）
CREATE TABLE users (
    user_id           VARCHAR(64) PRIMARY KEY,         -- 统一内部标识，如 'u_xxx'
    display_name      VARCHAR(128),
    avatar_url        VARCHAR(512),
    is_platform_admin BOOLEAN DEFAULT FALSE,           -- 平台管理员标记
    created_at        TIMESTAMPTZ DEFAULT NOW(),
    last_login_at     TIMESTAMPTZ
);

-- 身份绑定表（支持同一用户绑定多个登录方式）
CREATE TABLE user_identities (
    id           SERIAL PRIMARY KEY,
    user_id      VARCHAR(64) NOT NULL REFERENCES users(user_id) ON DELETE CASCADE,
    provider     VARCHAR(32) NOT NULL,                 -- 'github' / 'phone' / 'ldap' / ...
    subject      VARCHAR(256) NOT NULL,                -- provider 内的唯一标识（如 GitHub user_id）
    display_name VARCHAR(128),                         -- 该来源的显示名
    linked_at    TIMESTAMPTZ DEFAULT NOW(),

    UNIQUE (provider, subject)
);

CREATE INDEX ix_user_identities_user ON user_identities (user_id);
```

OIDC 登录时：查 `user_identities` 按 `(provider='github', subject=<github_id>)` 匹配；找不到则创建新 `users` 记录并插入对应 `user_identities` 行。

### 3.2.3 JWT 中间件

```go
// internal/gateway/middleware/auth.go

func AuthMiddleware(auth *Auth) gin.HandlerFunc {
    return func(c *gin.Context) {
        token := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
        
        claims, err := auth.ValidateJWT(token)
        if err != nil {
            c.AbortWithStatusJSON(401, gin.H{"error": "unauthorized"})
            return
        }
        
        c.Set("user_id", claims.UserID)
        c.Next()
    }
}
```

## 3.3 RBAC 中间件

```go
// internal/gateway/middleware/rbac.go

// Team 级别权限检查
func RequireTeamRole(store *pg.Store, roles ...string) gin.HandlerFunc {
    return func(c *gin.Context) {
        userID := c.GetString("user_id")
        teamID := c.Param("team_id")
        
        member, _ := store.GetTeamMember(c, teamID, userID)
        for _, r := range roles {
            if member.Role == r { c.Next(); return }
        }
        c.AbortWithStatusJSON(403, gin.H{"error": "forbidden"})
    }
}

// Agent 级别权限检查
func RequireAgentRole(store *pg.Store, roles ...string) gin.HandlerFunc {
    return func(c *gin.Context) {
        userID := c.GetString("user_id")
        agentID := c.Param("agent_id")
        
        // Team Owner 直接放行
        if store.IsTeamOwner(c, agentID, userID) { c.Next(); return }
        
        // 检查 Agent 级 RBAC
        member, _ := store.GetAgentMember(c, agentID, userID)
        for _, r := range roles {
            if member.Role == r { c.Next(); return }
        }
        c.AbortWithStatusJSON(403, gin.H{"error": "forbidden"})
    }
}
```

## 3.4 C 端：多来源用户身份映射

C 端用户通过飞书/钉钉/企微接入时，需要将各渠道的 user_id 映射为统一 uid。

> **说明**：`user_mappings` 专门用于 **C 端用户**（IM 渠道来的终端用户）的身份映射；`user_identities` 专门用于 **B 端平台用户**（Web 登录管理后台的运营/开发人员）的登录身份。两者不互用。

```sql
CREATE TABLE user_mappings (
    id              SERIAL PRIMARY KEY,
    uid             VARCHAR(64) NOT NULL,       -- 统一内部标识
    source          VARCHAR(32) NOT NULL,       -- 'feishu' / 'dingtalk' / 'wecom'
    source_user_id  VARCHAR(256) NOT NULL,      -- 来源系统原始 ID
    display_name    VARCHAR(128),
    linked_at       TIMESTAMPTZ DEFAULT NOW(),
    
    UNIQUE (source, source_user_id)
);
```

**映射逻辑**：
- IM 消息到达 → 解析出 (source, source_user_id)
- 查 user_mappings 表 → 找到 uid
- 找不到时自动创建 uid 并插入映射
- 下游模块（记忆、线程、审批）全部用 uid

## 3.5 将来扩展

- **更多 OIDC Provider**：GitLab、Google Workspace、LDAP（通过在 `user_identities` 表增加对应 provider 记录实现，无需改表结构）
- **SAML**：企业 SSO 对接
- **手机号登录**：provider='phone'，subject=手机号
