# Implementation Tasks: redesign-web-login

## 1. 登录页重写

- [ ] 1.1 重写 `web/src/pages/Login/index.tsx`：浅灰渐变背景 + 白色细边框大圆角卡片（380px）+ 极简 logo + 标题副标题
- [ ] 1.2 用户名密码 antd Form（自写，不用 LoginForm），胶囊主按钮（border-radius:980px，#0a84ff）
- [ ] 1.3 `handlePasswordLogin` 调 `POST /api/auth/login`，成功走 setJWT + /api/auth/me + onboarding 跳转；401 显示"用户名或密码错误"
- [ ] 1.4 GitHub 圆形按钮（44px 圆，GithubOutlined），调 handleGithubLogin
- [ ] 1.5 删除 devHint Alert + JWT 直填 ProFormText + 所有"开发者入口"
- [ ] 1.6 卡片固定宽度 + box-sizing，`global.less` 加 `html,body{overflow-x:hidden}`

## 2. Alert message→title 全仓清理

- [ ] 2.1 ChatWindow.tsx Alert message→title
- [ ] 2.2 OneTimeSecretModal.tsx Alert message→title
- [ ] 2.3 agents/tabs/TestTab.tsx Alert message→title
- [ ] 2.4 eval/Compare.tsx Alert message→title
- [ ] 2.5 eval/ScenarioEditor.tsx Alert message→title
- [ ] 2.6 eval/RunDetail.tsx Alert message→title（2 处）
- [ ] 2.7 share/EvalReport.tsx Alert message→title（3 处）
- [ ] 2.8 验证控制台无 `[antd: Alert] message is deprecated` 警告

## 3. 验证

- [ ] 3.1 `npm run typecheck`（或 tsc）0 error
- [ ] 3.2 `npm run lint` 改动文件 0 error
- [ ] 3.3 `npm run build` 通过
- [ ] 3.4 手动验证：登录页密码登录（依赖 add-password-auth 后端）/ GitHub 跳转 / 无左右滚动条 / 控制台无 Alert 警告
- [ ] 3.5 `openspec validate redesign-web-login --strict` 通过
