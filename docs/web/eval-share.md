# 评估报告分享

评估运行结果可通过分享链接对外公开访问，无需登录。

## 生成分享链接

在 RunDetail Dashboard 顶部点「分享」按钮，弹出 Modal：

- 「需要密码？」Switch：开启后填密码（bcrypt 加密存储）。
- 点「生成链接」调 `POST /api/agents/:name/eval/runs/:rid/share`（需 Agent admin 角色），返回 `share_token` + `share_url` + `expires_at`。
- 链接一次性展示，含复制按钮 + 过期时间。**关闭 Modal 后无法再查看链接**（需重新生成）。

分享链接有效期 30 天（`eval.ShareExpiry`）。

## 访问分享报告

分享 URL 形如 `/share/eval/:token`，是**独立公开路由**（不渲染 ProLayout、无 JWT）。

### 密码保护

- 若分享者设置了密码，首次访问返回 `401 share_password_required`，前端弹出密码框。
- 用户输入密码后带 `X-Share-Password` header 重新请求。
- 密码错误同样返回 401（前端提示重试）。

### 过期 / 无效

- `410 share_token_expired`：渲染过期页「评估报告已过期，请联系分享者重新生成」+「访问 pheromoneai」按钮。
- `401 share_token_invalid`：渲染无效页「分享链接无效」。

### 报告内容

成功访问（200）渲染只读 Dashboard（与 RunDetail 同款组件，但无分享/导出/取消按钮）：

- 顶部 Banner：「这是只读评估报告 · 由 pheromoneai 生成 · {expires_at} 过期」
- 状态 + 通过率（环形）+ 总 Token + 总耗时
- 执行时间线（test_case × step）
- 工具调用 / Token 分布 / Judge 分数图表

### 访问统计

后端异步 `IncrementShareAccess` 累计访问次数（不阻塞响应）。

## 安全

- 分享 token 为 32 字节 base64url（43 字符），密码用 bcrypt cost 12 存储。
- 分享页无 JWT，仅靠 token + 可选密码鉴权。
- RunDetail 的「分享」按钮需 Agent admin 角色（`RequireAgentRole(admin)`）。
