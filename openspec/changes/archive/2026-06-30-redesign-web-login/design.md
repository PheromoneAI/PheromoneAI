## Context

Login 页用 ProComponents `LoginForm`，devHint Alert 触发 antd v5 后期 `message` 弃用警告。全仓 9 处 `Alert message=`（登录页 + 8 处业务页）。登录页容器 `minHeight:100vh` flex 居中 + 内层 `width:380`，但未设 `overflow-x`，且全仓 `global.less` 无 `overflow-x:hidden` 兜底。开发态 JWT 直填表单与 GitHub OAuth 并存。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.1。

## Goals / Non-Goals

**Goals:**
- Apple 浅色风格登录页（浅灰渐变 + 白卡片 + 胶囊按钮）。
- 用户名密码为主登录方式，真实接线 `POST /api/auth/login`。
- GitHub 圆形次级按钮。
- 删除 devHint Alert + 开发态 JWT 直填。
- 修复左右滚动条。
- 全仓 Alert `message→title` 清理。

**Non-Goals:**
- 深色/跟随系统主题切换（后续）。
- 忘记密码/注册流程（后续）。
- 后端密码登录端点（`add-password-auth`）。

## Decisions

### 决策 1：用 LoginForm 还是自写

- **自写**（antd Form + Card），不用 ProComponents `LoginForm`。
- **理由**：Apple 风格高度定制（渐变背景、胶囊按钮、圆形 GitHub、极简 logo），LoginForm 模板化样式反而碍事。自写可控。

### 决策 2：密码表单真实接线

- `handlePasswordLogin` 调 `POST /api/auth/login`，成功拿 token 走与 GitHub 回调相同的 `setJWT` + `/api/auth/me` + onboarding 跳转路径。
- 失败 401 显示"用户名或密码错误"（与后端统一 401 一致）。
- **不写"即将开放"占位**，因 `add-password-auth` 同期实现。

### 决策 3：GitHub 圆形按钮

- 44px 圆，白底细边框，`GithubOutlined` 图标，点击 `handleGithubLogin`。放在"或使用以下方式"分隔下。真正可用。

### 决策 4：删除开发态

- 删 devHint Alert + JWT 直填 ProFormText。不保留任何"开发者入口"（用户明确：有密码登录就不需要）。生产构建自然不出现。

### 决策 5：滚动条修复

- 卡片 `width:380px` 固定 + `box-sizing:border-box`（global.less 已有 `*{box-sizing}`）。
- `global.less` 加 `html,body{overflow-x:hidden}` 全局兜底（业务页 Fluid 宽度也有横向滚动风险，一并兜底）。

### 决策 6：全仓 Alert message→title

- 8 处业务页 Alert 的 `message=` 改 `title=`（antd v5 后期 `message` 弃用，`title` 替代）。登录页 Alert 直接删除。
- 统一清理避免控制台噪音，与本 change 视觉重设计一并交付。

## Risks / Trade-offs

- [密码后端未就绪时前端报错] → 依赖 `add-password-auth` 先合并；apply 顺序保证后端先。
- [自写 LoginForm 失去 ProComponents 校验便利] → antd Form 校验足够，可控性更重要。
- [overflow-x:hidden 影响业务页] → 仅 `overflow-x`，业务页本不该横向滚动；若有正当横向内容（代码块）需局部 `overflow-x:auto`，不受全局影响。

## Migration Plan

无后端。部署：前端构建发布。回滚还原 Login/index.tsx。

## Open Questions

无。
