# D16. 前端架构

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 16.1 技术栈

| 项 | 选择 |
|----|------|
| 框架 | React 18 |
| 语言 | TypeScript |
| 构建 | Vite |
| 路由 | React Router v6 |
| 状态管理 | Zustand (轻量) |
| HTTP | fetch + SSE (EventSource) |
| UI 组件 | 自定义组件（参考 Dify 风格） |
| 代码规范 | ESLint + Prettier |

## 16.2 路由设计

```
/login                    ← GitHub OIDC 登录跳转
/teams                    ← Team 列表
/teams/:tid               ← Team 下的 Agent 列表
/teams/:tid/members       ← Team 成员管理
/teams/:tid/models        ← Team 模型管理
/teams/:tid/agents/new    ← 创建 Agent
/agents/:name             ← Agent 详情
  ├── /config             ← 配置 (SOUL/模型/Skills/Tools/MCP)
  ├── /test               ← 沙盒测试 (内嵌聊天)
  ├── /channels           ← 渠道配置 (飞书/...)
  ├── /api                ← API 凭证管理
  ├── /logs               ← 调用日志
  ├── /eval               ← 评估面板
  └── /settings           ← 可见性/owners/删除
/agents/:name/chats/:tid  ← 历史聊天记录
```

## 16.3 核心组件

```
App
├── LoginPage
├── TeamList
├── TeamDetail
│   ├── AgentCard[]
│   ├── MemberList
│   └── ModelConfig
├── AgentDetail (Tab 切换)
│   ├── ConfigTab        ← SOUL/MCP/Skill/Tool 配置表单
│   ├── TestTab          ← 聊天窗口 + SSE 消费者
│   │   ├── ChatMessages  ← 消息列表 (含思考步骤/工具调用)
│   │   └── ChatInput     ← 输入框 + 发送按钮
│   ├── ChannelTab       ← 飞书/钉钉/企微 配置
│   ├── ApiTab           ← Token/AK:SK 管理 + curl 示例
│   ├── LogsTab          ← 调用记录列表
│   ├── EvalTab          ← 评估面板
│   └── SettingsTab      ← 可见性/owners/删除
└── ChatHistory          ← 历史会话
```

## 16.4 SSE 消费者

```typescript
// web/src/hooks/useSSE.ts

function useSSE(runId: string) {
  const [events, setEvents] = useState<RunEvent[]>([]);
  
  useEffect(() => {
    const url = `/api/threads/${threadId}/runs/${runId}/join`;
    const source = new EventSource(url);
    
    source.onmessage = (e) => {
      const event = JSON.parse(e.data);
      setEvents(prev => [...prev, event]);
      
      if (event.type === 'end' || event.type === 'error') {
        source.close();
      }
    };
    
    source.onerror = () => {
      // 断线重连: EventSource 自动重试
    };
    
    return () => source.close();
  }, [runId]);
  
  return events;
}
```

## 16.5 聊天消息格式

SSE 事件流中的消息类型：

```typescript
type RunEvent =
  | { type: 'token'; text: string }              // 打字机 token
  | { type: 'thinking'; text: string }            // 思考过程
  | { type: 'tool_call'; tool: string; input: any } // 工具调用
  | { type: 'tool_result'; tool: string; output: any } // 工具结果
  | { type: 'error'; message: string }            // 错误
  | { type: 'end'; usage: TokenUsage }            // 结束
```

## 16.6 状态管理

```typescript
// web/src/store/useAuthStore.ts
interface AuthState {
  user: User | null;
  jwt: string | null;
  login: () => void;
  logout: () => void;
}

// web/src/store/useChatStore.ts  
interface ChatState {
  messages: Message[];
  isStreaming: boolean;
  send: (text: string) => Promise<void>;
  clear: () => void;
}
```

## 16.7 项目结构

```
web/
├── src/
│   ├── main.tsx               # 入口
│   ├── App.tsx                # 路由 + 布局
│   ├── pages/
│   │   ├── LoginPage.tsx
│   │   ├── TeamListPage.tsx
│   │   ├── TeamDetailPage.tsx
│   │   └── AgentDetailPage.tsx
│   ├── components/
│   │   ├── chat/
│   │   │   ├── ChatWindow.tsx
│   │   │   ├── ChatMessage.tsx
│   │   │   └── ChatInput.tsx
│   │   ├── agent/
│   │   │   ├── AgentCard.tsx
│   │   │   ├── ConfigForm.tsx
│   │   │   └── TokenManager.tsx
│   │   └── ui/
│   │       ├── TabBar.tsx
│   │       ├── Modal.tsx
│   │       └── Loading.tsx
│   ├── hooks/
│   │   ├── useSSE.ts
│   │   └── useAuth.ts
│   ├── store/
│   │   ├── useAuthStore.ts
│   │   └── useChatStore.ts
│   ├── api/
│   │   └── client.ts          # fetch 封装 + JWT 自动注入
│   └── types/
│       └── index.ts
├── package.json
└── vite.config.ts
```
