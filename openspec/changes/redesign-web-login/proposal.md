## Why

登录页当前用 ProComponents `LoginForm`，devHint `Alert` 触发 antd 弃用警告（`message` 应改 `title`），默认是"JWT 直填"开发态表单，GitHub 在次要位置，登录按钮区域有左右滚动条。需重设计为 Apple 浅色风格，用户名密码为主登录方式（依赖 `add-password-auth`），GitHub 作圆形次级选项，修复滚动条与 Alert 警告。

完整设计见 `docs/superpowers/specs/2026-06-30-login-workspace-ui-redesign-design.md` §3.1。

## What Changes

- 重写 `web/src/pages/Login/index.tsx`：Apple 浅色风格（浅灰渐变背景 + 白色细边框大圆角卡片 + 极简 logo + 胶囊主按钮）。
- 用户名密码表单为主登录方式，调 `POST /api/auth/login`（依赖 `add-password-auth` 后端），真实接线（非占位）。
- GitHub 登录改为圆形次级按钮（44px 圆，白底细边框），调现有 `handleGithubLogin`。
- 删除 devHint `Alert`（同时消除 `message=` 弃用警告）+ 删除开发态 JWT 直填表单（不保留开发者入口，因有密码登录）。
- 卡片固定宽度 + `box-sizing:border-box` + `global.less` 加 `html,body{overflow-x:hidden}` 修复左右滚动条。
- **全仓 Alert `message` → `title` 清理**：8 处（ChatWindow/OneTimeSecretModal/TestTab/eval Compare/ScenarioEditor/RunDetail/EvalReport）统一改 `title=`，消除控制台弃用警告噪音。

## Capabilities

### New Capabilities
<!-- 无 -->

### Modified Capabilities
- `web-frontend`: 登录页重设计为 Apple 浅色风格 + 密码登录主入口 + GitHub 圆形次级 + 删除开发态 + 滚动条修复；新增 Alert `title` 替换 `message` 的全局约定。

## Impact

- **前端代码**：`web/src/pages/Login/index.tsx`（重写）、`web/src/global.less`（overflow-x 兜底）、8 处 `Alert message=` 改 `title=`。
- **依赖**：`add-password-auth` 的 `POST /api/auth/login` 端点（前端调它）。
- **后端**：无（本 change 纯前端）。
