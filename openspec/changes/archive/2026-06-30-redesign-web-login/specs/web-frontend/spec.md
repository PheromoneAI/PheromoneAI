## MODIFIED Requirements

### Requirement: 登录与 OIDC 回调流程

系统 SHALL 在 Login 页提供用户名密码（主）与 GitHub OIDC（次）两种登录入口，回调页解析 token 后按 onboarding 状态跳转。登录页采用 Apple 浅色风格，修复左右滚动条，删除开发态 JWT 直填。

#### Scenario: Login 入口（Apple 浅色风格）

- **WHEN** 访问 `/login`
- **THEN** 渲染浅灰渐变背景 + 白色细边框大圆角卡片（宽度 380px，box-sizing border-box）
- **AND** 卡片含极简 logo + 标题"登录到 PheromoneAI" + 用户名/密码输入框 + 胶囊主按钮"登录"
- **AND** 主按钮点击 → POST `/api/auth/login` `{username, password}`
  - 成功 → 走与 OIDC 回调相同的 setJWT + /api/auth/me + onboarding 跳转路径
  - 401 → 显示"用户名或密码错误"
- **AND** 卡片下方"或使用以下方式"分隔 + GitHub 圆形按钮（44px 圆，白底细边框），点击 → `window.location.href = '/api/auth/github/start'`

#### Scenario: 删除开发态

- **WHEN** 渲染 Login 页
- **THEN** SHALL NOT 渲染 devHint Alert（消除 antd `message` 弃用警告）
- **AND** SHALL NOT 渲染 JWT 直填表单或任何"开发者入口"（已有密码登录）

#### Scenario: 无左右滚动条

- **WHEN** 渲染 Login 页
- **THEN** 登录按钮区域 SHALL NOT 出现左右滚动条
- **AND** 卡片固定宽度 + `global.less` 全局 `html,body{overflow-x:hidden}` 兜底

#### Scenario: AuthCallback 处理

- **WHEN** 浏览器到达 `/auth/callback?token=<jwt>`
- **THEN** 前端依序：
  1. 调 `useAuthStore.setAuth(token)` 持久化
  2. fetch `/api/auth/me` 拿 user info 写入 model
  3. fetch `/api/onboarding` 判断 has_team
  4. has_team=true → 跳 `/teams`；false → 跳 `/onboarding`

#### Scenario: 已登录访问 /login

- **WHEN** 已登录用户访问 `/login`
- **THEN** 自动 redirect `/teams`（不展示登录页）

## ADDED Requirements

### Requirement: Alert title 替换 message

系统 SHALL 将全仓 antd `Alert` 组件的 `message` prop 替换为 `title`（antd v5 后期 `message` 已弃用），消除控制台弃用警告。涉及登录页（删除）、聊天窗、一次性密钥弹窗、Agent 测试 Tab、评估对比/场景/运行详情、分享报告页等处。

#### Scenario: 全仓 Alert 使用 title

- **WHEN** 任何页面渲染 antd `Alert`
- **THEN** SHALL 使用 `title` prop 而非 `message` prop
- **AND** 浏览器控制台 SHALL NOT 出现 `[antd: Alert] message is deprecated` 警告
