# D15. 渠道对接（飞书优先）

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 15.1 优先级

| 渠道 | 状态 | 说明 |
|------|:----:|------|
| 飞书 | 🚧 优先 | 内部主要 IM 工具 |
| 钉钉 | 📋 后续 | |
| 企业微信 | 📋 后续 | |

## 15.2 飞书接入架构

```
飞书服务器
  │
  │ POST (消息回调)
  ▼
┌─────────────────────────┐
│  pheromoneai Gateway       │
│  /api/webhook/feishu     │
│                          │
│  1. 验签 (app_secret)    │
│  2. 解析消息             │
│  3. 匹配路由规则         │
│  4. 创建 run → runs 表   │
│  5. Worker 执行          │
│  6. 结果通过飞书 API 回复 │
└─────────────────────────┘
```

## 15.3 配置流程

```
Agent 详情页 → 「渠道」Tab → 启用飞书

1. 飞书开放平台创建应用:
   - 获取 App ID + App Secret
   - 配置消息卡片能力
   - 配置回调地址: https://pheromoneai.example.com/api/webhook/feishu

2. pheromoneai 端配置:
   - 填入 App ID + App Secret (加密存储)
   - 配置路由规则: 群聊 / 关键词 / 命令
   
3. 启用 → Agent 在飞书中可用
```

## 15.4 路由规则

```json
{
  "feishu": {
    "enabled": true,
    "app_id": "cli_xxx",
    "app_secret_encrypted": "enc:xxx",
    "routes": [
      {"type": "group", "group_id": "oc_xxx"},
      {"type": "keyword", "keywords": ["/翻译", "/改写"]}
    ]
  }
}
```

## 15.5 Webhook 处理

```go
// internal/gateway/handler/webhook.go

func (h *WebhookHandler) HandleFeishu(c *gin.Context) {
    // 1. 验签
    body, _ := io.ReadAll(c.Request.Body)
    if !feishu.VerifySignature(h.appSecret, c.Request.Header, body) {
        c.JSON(401, gin.H{"error": "invalid signature"})
        return
    }
    
    // 2. 解析消息
    msg := feishu.ParseMessage(body)
    
    // 3. 匹配路由 → 找到 target Agent
    agent := h.router.Match(msg.ChatID, msg.Content)
    if agent == nil {
        return // 不回复
    }
    
    // 4. 身份映射
    uid := h.identity.Resolve("feishu", msg.SenderID)
    
    // 5. 创建 run
    run := &Run{
        AssistantID: agent.ID,
        UserID:      uid,
        ThreadID:    h.resolveThread(msg.ChatID),
        Input:       msg.Content,
        Source:      "feishu",
    }
    h.runStore.Insert(c, run)
    
    // 6. 异步等待结果 → 飞书 API 回复
    go h.waitAndReply(run.RunID, msg.ChatID)
    
    c.JSON(200, gin.H{"status": "accepted"})
}
```

## 15.6 消息回复

```
Worker 执行完成 → runs.status = 'success'
  → webhook handler 的 waitAndReply goroutine 检测到完成
  → 调飞书 API 发送消息卡片:
    POST https://open.feishu.cn/open-apis/im/v1/messages
    {
      "receive_id": "oc_xxx",
      "msg_type": "interactive",
      "content": "{...卡片 JSON...}"
    }
```

## 15.7 存储

Agent 的渠道配置存在 `agent_channels` 表（JSONB），凭证 AES-256-GCM 加密：

| 字段 | 内容 |
|------|------|
| `agent_id` | 关联 Agent |
| `channel_type` | `feishu` |
| `credential_json` | `{"app_id":"xxx", "app_secret_encrypted":"enc:xxx"}` |
| `route_config` | `{"type":"keyword", "keywords":["/翻译"]}` |

## 15.8 将来扩展

- **钉钉**：类似飞书，验签方式不同（钉钉用 SHA256）
- **企业微信**：类似，消息格式不同
- **Slack / Discord / Telegram**：需时再加
- **统一渠道抽象**：`ChannelProvider` 接口，各渠道实现
