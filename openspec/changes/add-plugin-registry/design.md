# Design Decisions

## ToolGroup 注册时机

| 方案 | 取舍 |
|------|------|
| `init()` 自注册 | 隐式，编译期错过难诊断 |
| 显式 `RegisterAllBuiltinGroups()` | 可控，启动顺序清晰 |

**采纳**：显式注册，与 LLMProvider 同样策略。

注册时机：Gateway 与 Worker main 启动早期（在 HTTP server 启动前、加载配置后）。Gateway 也需要注册（用于 `/api/skills`、`/api/agents/{name}/tool-groups` 等端点校验 tool group 是否存在）。

## SKILL.md 大小限制

| 限制 | 1 MB |
|------|-----|
| 理由 | 一个 Skill 是设计模式 / 工作流描述，正文千行已极致；超过即误用 |

超过限制返回 413 `skill_too_large`，提示拆分。

## SKILL.md 内容校验

仅做最低限度校验：

| 校验项 | 行为 |
|-------|------|
| 大小 ≤ 1MB | 超过 413 |
| UTF-8 编码 | 否则 400 |
| YAML frontmatter 含 `name` + `description` | 否则 400 |

**不做**：
- Markdown 语法校验（合法 Markdown 边界模糊）
- Tool 引用合法性校验（运行时由 eino 处理）
- SKILL.md 模板差异检查

未来若需要，再加 `validate_strict=true` 参数。

## ObjectStore 抽象

接口设计兼顾本地开发（MinIO）与生产（S3）：

```go
type ObjectStore interface {
    Put(ctx, bucket, key, data, contentType) (storageURL, error)
    Get(ctx, storageURL) ([]byte, error)
    Delete(ctx, storageURL) error
}
```

`storageURL` 形如 `s3://skills-bucket/skills/{skill_id}/SKILL.md`，前缀 `s3://` 由 ObjectStore 实现解释。

选 `minio-go/v7`：
- 同时兼容 S3 / MinIO / 腾讯 COS / 阿里 OSS（任何 S3 协议实现）
- 比 `aws-sdk-go-v2` 体积小一半

不选：aws-sdk-go-v2（生产可能用 K8s 内的 MinIO 而非 AWS S3，依赖太重）

## 内置 Tool 黑名单（SSRF 防护）

`fetch_url` 拒绝以下目标：

- localhost / 127.x / 0.0.0.0
- 内网网段：10.x / 172.16-31.x / 192.168.x
- 云元数据：169.254.169.254
- 链路本地：169.254.x / fe80::
- IPv6 ULA: fc00::/7

实现：先 DNS 解析得到 IP，再用 `netip.Addr.IsPrivate()` 等判断。

不依赖 `net.LookupIP` 直接 dial，因为 DNS rebinding 攻击：先返回外网 IP 通过校验，再返回内网 IP 实际请求。采用 `http.Transport.DialContext` 自定义 dial，对实际连接的 IP 二次校验。

## File Tool 沙盒

`read_file` / `write_file` 仅允许在 `sandbox_root/{run_id}/` 内操作：

```go
fullPath := filepath.Join(sandboxRoot, runID, cleanedPath)
if !strings.HasPrefix(fullPath, filepath.Clean(sandboxRoot+"/"+runID)+string(os.PathSeparator)) {
    return ErrPathEscape
}
```

注意：`filepath.Clean` 会规范化 `../`，但仍需前缀检查兜底。

每个 run 一个隔离目录，run 结束后由 cronjob 清理（Phase 10）。

## MCP headers 加密字段

`mcp_servers.headers` 是 JSONB，存任意 HTTP header。其中 `Authorization`、`X-API-Key` 等敏感字段必须加密：

```jsonc
{
  "Authorization": {"_encrypted": true, "value": "<base64 cipher>"},
  "Content-Type": "application/json"
}
```

读取时：

```go
for k, v := range headers {
    if m, ok := v.(map[string]any); ok && m["_encrypted"] == true {
        headers[k] = Decrypt(m["value"].(string))
    }
}
```

写入时由 handler 自动识别约定字段名加密（白名单 + 大小写不敏感）。

不实现"全字段加密"：会让 DB 调试与查询非常麻烦。

## LoadCapabilities 缓存粒度

| 粒度 | 取舍 |
|------|------|
| 全 Agent 一份 | 简单，但 Agent 配置改动整体失效 |
| 按 (agent_id, version) | Agent 没有版本号，复杂 |

**采纳**：按 agent_id 缓存。任何能力相关字段变更（skills / mcp_servers / tool_groups）触发失效。

容量 1024，TTL 60s：足以覆盖一个 Worker 进程内的热点 Agent（典型 < 200 个），TTL 兜底防止 Pub/Sub 漏发。

## Redis Pub/Sub 失效

跨 Worker 进程的缓存失效：

```
Gateway PUBLISH agent:{id}:invalidate
Worker SUBSCRIBE agent:* → 调 loader.Invalidate(id)
```

Pub/Sub 是 fire-and-forget：

- Worker 宕机重启时丢失消息：TTL 60s 兜底
- 多 Worker 实例可订阅同一频道：每个实例独立维护缓存

不引入 Redis Stream 做可靠投递（Pub/Sub 简单够用）。

## PUT vs PATCH 关联接口

| 接口 | 语义 |
|------|------|
| `PUT /api/agents/{name}/skills` | 全量替换 |
| `PATCH /api/agents/{name}/tool-groups` | 仅改 tool_groups 字段 |

为什么 skills 用 PUT：

- Agent 关联 Skill 数量少（典型 < 10）
- 前端发整个数组比逐条增删简单
- 事务内 DELETE + INSERT 操作明确，无并发冲突

为什么 tool_groups 用 PATCH：

- 只是单字段 JSONB，PATCH 语义更准
- 一致 RESTful

## Tool 引用合法性校验时机

| 时机 | 行为 |
|------|------|
| Agent 创建 / 修改 tool_groups 时 | 校验数组内每项在 `tool.ListGroups()` 中 |
| Agent 加载（执行）时 | 不再校验，按当前 Tool Group 注册情况过滤（缺失的项忽略 + warn 日志）|

理由：编译期注册的 Tool 不会动态变更。校验前置到写入路径。

## Skill 删除强制 vs 限流

| 方案 | 取舍 |
|------|------|
| 删除前必须先解关联（用户操作） | 安全，但用户繁琐 |
| `?force=true` 平台 Admin 强制 | 兜底，写审计日志 |

**采纳**：默认拒绝（409）+ `?force=true` 强制（仅 Platform Admin），强制时写一条 `slog.Warn` 含被清理的 Agent 列表。

## 不支持的能力（v0.1）

| 能力 | 原因 |
|------|------|
| 自定义 Tool 运行时注册 | 沙盒 / 安全复杂 |
| Skill ZIP 多文件 | spec 明确 v0.1 单文件 |
| MCP 连通性测试 | 接入流程长，v0.2 |
| Skill 版本升级 / 灰度 | v0.2 |
| `tool_search_enabled` 工具按需搜索 | v0.2 |

## 暂不引入

| 库 | 暂不引入原因 |
|----|-------------|
| go-readability v3 alpha | 用 stable v2 |
| AWS SDK Go v2 | minio-go 足够 |
| OAuth library for MCP | v0.1 不实现 MCP OAuth |
| HashiCorp Vault SDK | 与 model-management 同步决策 |
