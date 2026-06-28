<!--
感谢贡献!请填写以下内容,便于 review。
关联的 OpenSpec change-id 请链接到对应 proposal。
-->

## 变更描述

<!-- 这部分做了什么、为什么。一两句话说清动机。 -->

## 关联 OpenSpec change

<!-- 格式:bootstrap-xxx / add-xxx;链接到 openspec/changes/<id>/proposal.md -->
- change-id: 
- proposal: 

## 测试方式

<!-- 如何验证本次变更。例如:
- `make lint` / `make test` 通过
- `make integration-test`(需 Docker)通过
- `cd web && pnpm typecheck && pnpm build` 通过
- 手动验证:...
-->
-

## 风险评估

<!-- 勾选并说明影响范围。无则填"无"。 -->

- [ ] 数据库变更(migration up/down 已验证可逆)
- [ ] 性能影响(连接池 / 超时 / 缓存策略)
- [ ] 安全影响(鉴权 / 密钥 / 依赖漏洞)
- [ ] 破坏性变更(API / 配置字段 / 契约)
- [ ] 无

## 检查清单

- [ ] 代码遵循项目约定(`openspec/project.md` 编码约定)
- [ ] 已跑 `make lint` + `make test`
- [ ] 涉及前端已跑 `pnpm typecheck` + `pnpm lint` + `pnpm build`
- [ ] 涉及 migration 已验证 down 可回滚
- [ ] commit message 遵循 Conventional Commits
