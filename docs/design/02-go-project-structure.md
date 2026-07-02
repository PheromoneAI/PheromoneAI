# D2. Go 工程结构

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 2.1 项目布局

遵循 Go 社区标准布局（[golang-standards/project-layout](https://github.com/golang-standards/project-layout)），结合 pheromoneai 自身特点：

```
pheromoneai/
├── cmd/
│   ├── gateway/main.go          # Gateway 服务入口
│   └── worker/main.go           # Worker 服务入口
│
├── internal/                    # 私有包，外部不可 import
│   ├── gateway/                 # Gateway 专属逻辑
│   │   ├── handler/             # HTTP handlers
│   │   │   ├── agents.go        # Agent CRUD API
│   │   │   ├── runs.go          # Run 创建/查询/取消
│   │   │   ├── threads.go       # Thread 管理
│   │   │   ├── teams.go         # Team 管理
│   │   │   ├── sse.go           # SSE 连接管理
│   │   │   └── webhook.go       # IM 渠道 webhook
│   │   ├── middleware/
│   │   │   ├── auth.go          # OIDC JWT 验证
│   │   │   ├── rbac.go          # Team/Agent RBAC
│   │   │   └── logging.go       # 请求日志
│   │   └── router.go            # 路由注册
│   │
│   ├── worker/                  # Worker 专属逻辑
│   │   ├── pool.go              # goroutine 并发池
│   │   ├── fetcher.go           # Advisory Lock 抢任务
│   │   ├── runner.go            # eino Graph 执行
│   │   ├── heartbeat.go         # 批量心跳
│   │   └── publisher.go         # Redis 事件发布
│   │
│   ├── agent/                   # Agent 核心（Gateway & Worker 共用）
│   │   ├── config.go            # Agent 配置加载
│   │   ├── graph.go             # eino Graph 构建
│   │   ├── tools.go             # Tool 注册与调用
│   │   ├── skills.go            # Skill 加载与执行
│   │   ├── mcp.go               # MCP Server 客户端
│   │   └── memory.go            # 记忆注入与提取
│   │
│   ├── a2a/                     # A2A 协议（Gateway & Worker 共用）
│   │   ├── card.go              # Agent Card 生成
│   │   ├── discovery.go         # discover_agents 实现
│   │   ├── call.go              # a2a_call 实现
│   │   └── message.go           # A2A Message 格式
│   │
│   ├── model/                   # 模型管理
│   │   ├── registry.go          # 模型注册表
│   │   ├── provider.go          # LLM Provider 接口
│   │   └── providers/           # 各 Provider 实现
│   │       ├── anthropic.go
│   │       ├── openai.go
│   │       └── local.go
│   │
│   ├── store/                   # 数据访问层
│   │   ├── pg/                  # PostgreSQL
│   │   │   ├── teams.go
│   │   │   ├── agents.go
│   │   │   ├── runs.go
│   │   │   ├── models.go
│   │   │   ├── memories.go
│   │   │   └── ...
│   │   └── redis/               # Redis
│   │       ├── stream.go        # Stream 操作
│   │       ├── pubsub.go        # Pub/Sub 操作
│   │       └── queue.go         # 记忆提取队列
│   │
│   └── auth/                    # 认证授权（共用）
│       ├── oidc.go              # OIDC Provider
│       ├── jwt.go               # JWT 签发/验证
│       └── rbac.go              # RBAC 决策引擎
│
├── pkg/                         # 可对外暴露的公共库
│   ├── errors/                  # 统一错误类型
│   └── api/                     # API 类型定义（供外部 SDK 使用）
│
├── api/                         # API 定义
│   └── openapi.yaml             # OpenAPI 3.0 规范
│
├── config/                      # 配置文件
│   ├── config.yaml              # 默认配置
│   └── config.example.yaml     # 配置示例
│
├── deploy/                      # 部署清单
│   ├── kubernetes/
│   │   ├── gateway.yaml
│   │   ├── worker.yaml
│   │   └── redis.yaml
│   └── docker/
│       ├── Dockerfile.gateway
│       └── Dockerfile.worker
│
├── scripts/                     # 工具脚本
│   ├── migrate.sh              # 数据库迁移
│   └── seed.sh                 # 种子数据
│
├── web/                         # 前端 (React + TypeScript)
│   ├── src/
│   │   ├── pages/
│   │   ├── components/
│   │   └── hooks/
│   └── package.json
│
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

## 2.2 关键设计决策

### 2.2.1 单仓库 (Monorepo)

Gateway 和 Worker 共享大量代码（Agent 构建、A2A、数据访问、认证），放在同一仓库减少版本不一致问题。

### 2.2.2 cmd/ 只放 main.go

`cmd/gateway/main.go` 只做依赖注入和启动，逻辑全在 `internal/` 里。两者各自编译为独立二进制。

### 2.2.3 internal/ 隔离

所有业务代码在 `internal/` 下，外部项目无法 import。`pkg/` 只放真正可复用的类型定义。

### 2.2.4 接口抽象

```go
// internal/agent/graph.go
type GraphRunner interface {
    Run(ctx context.Context, input *RunInput) (<-chan *Event, error)
}

// internal/model/provider.go
type LLMProvider interface {
    Chat(ctx context.Context, req *ChatRequest) (*ChatResponse, error)
    ChatStream(ctx context.Context, req *ChatRequest) (<-chan *TokenEvent, error)
}

// internal/store/pg/runs.go
type RunStore interface {
    Insert(ctx context.Context, run *Run) error
    FetchAndLock(ctx context.Context, workerID string) (*Run, error)
    UpdateStatus(ctx context.Context, runID string, status string) error
}
```

### 2.2.5 依赖注入

使用 Go 标准的构造函数注入，不用框架：

```go
// cmd/gateway/main.go
func main() {
    cfg := config.Load()
    db := pg.Connect(cfg.DatabaseURL)
    redis := redis.Connect(cfg.RedisURL)
    auth := authpkg.New(cfg.OIDC)
    
    runStore := pg.NewRunStore(db)
    agentStore := pg.NewAgentStore(db)
    
    srv := gateway.NewServer(gateway.Deps{
        Auth:      auth,
        RunStore:  runStore,
        AgentStore: agentStore,
        Redis:     redis,
    })
    
    srv.ListenAndServe(":8080")
}
```

## 2.3 编译与运行

```makefile
# Makefile
.PHONY: build run-gateway run-worker test

build:
    go build -o bin/gateway ./cmd/gateway
    go build -o bin/worker ./cmd/worker

run-gateway:
    go run ./cmd/gateway -config ./config/config.yaml

run-worker:
    go run ./cmd/worker -config ./config/config.yaml

test:
    go test ./internal/...

lint:
    golangci-lint run ./...
```
