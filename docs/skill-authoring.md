# Skill 编写指南

Skill 是 pheromoneai 中可复用的能力描述文件（`SKILL.md`），Agent 通过 `agent_skills` 关联表挂载。本文档说明 SKILL.md 的格式、校验规则与最佳实践。

## 文件格式

SKILL.md 由两部分组成：YAML frontmatter + Markdown 正文。

```markdown
---
name: code-reviewer
description: 审查 Git diff，给出可执行的改进建议
version: 1.0.0
---

# Code Reviewer

当 Agent 收到代码审查请求时，按以下步骤执行：

1. 读取目标分支与基线的 diff
2. 按文件分组，识别变更类型（feat/fix/refactor）
3. 对每个变更给出：问题 / 建议 / 严重级别

## 约定

- 不评论风格细节（交给 linter）
- 严重级别：blocker / warning / nit
```

## frontmatter 字段

| 字段 | 必填 | 说明 |
|------|:---:|------|
| `name` | ✅ | Skill 唯一标识，`VARCHAR(64)`，全局 UNIQUE；建议 kebab-case |
| `description` | ✅ | 一句话说明用途，给 LLM 看的能力摘要 |
| `version` | ❌ | 语义化版本，默认 `1.0.0` |

> v0.1 仅校验 `name` + `description`。`allowed_tools` / `license` / `compatibility` 等字段通过 API 设置，不写在 frontmatter。

## 校验规则（上传时）

上传 `POST /api/skills`（multipart，字段 `skill_md`）时执行：

| 校验 | 失败行为 |
|------|---------|
| 文件大小 ≤ 1MB | 413 `skill_too_large` |
| UTF-8 编码 | 400 `skill_invalid` |
| YAML frontmatter 以 `---` 起、`---` 止 | 400 `skill_invalid` |
| frontmatter 含非空 `name` + `description` | 400 `skill_invalid` |

**不做**：Markdown 语法校验、Tool 引用合法性校验（运行时由 eino 处理）。

## source（来源）

上传时由调用者身份决定 `skill_source`：

- 平台 Admin 上传 → `builtin`（平台内置，无 `created_by`）
- 普通用户上传 → `organization`（组织级，记录 `created_by`，仅创建者或平台 Admin 可改/删）

> `custom` 是 DB CHECK 允许的第三种来源，v0.1 不使用，预留给未来用户自定义 Skill。

## 最佳实践

1. **一个 Skill 一件事**：超过 1MB 说明在塞多个能力，应拆分。
2. **description 写清触发场景**：LLM 据 description 决定何时调用该 Skill。
3. **正文用步骤化结构**：编号步骤 + 子标题，便于 LLM 遵循。
4. **不引用具体 Tool 名**：Tool 绑定在 Agent 级，Skill 只描述流程。

## 存储

SKILL.md 内容存对象存储（`s3://pheromoneai-skills/{skill_id}/SKILL.md`），`skills_registry.storage_url` 持有该 handle，`storage_sha256` + `storage_size` 由上传时计算。`GET /api/skills/{sid}` 返回元数据 + 全文（`content` 字段）。
EOF
