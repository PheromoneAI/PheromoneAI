# PheromoneAI 开发模式启动指南

本文档介绍如何在本地开发环境中启动 PheromoneAI 项目。

## 前置要求

- Go 1.21+
- Node.js 18+ (推荐使用 nvm 管理)
- pnpm
- Docker (用于 PostgreSQL、Redis、MinIO)

## 环境变量配置

项目需要以下环境变量，建议创建 `configs/.env` 文件：

```bash
# 数据库配置
PHEROMONEAI_DATABASE_PASSWORD=pheromoneai

# JWT 密钥 (>= 32 字符)
PHEROMONEAI_JWT_SECRET=ThK/qbUexFRmqg367yTNlcRT+2NLizt0NpqvWPclBeo6UZjFi/9UTtRNv4U2yDR

# 加密密钥 (base64 编码的 32 字节)
PHEROMONEAI_CRYPTO_ENCRYPTION_KEY=S/qG6zh4XchaYFV1+/QdjX0h3qyIchzjS1MUWlNakY0=

# GitHub OIDC 配置 (admin 服务需要)
PHEROMONEAI_AUTH_OIDC_CLIENT_ID=test_client_id
PHEROMONEAI_AUTH_OIDC_CLIENT_SECRET=test_client_secret
PHEROMONEAI_AUTH_OIDC_REDIRECT_URL=http://localhost:8080/api/auth/callback

# MinIO 对象存储配置
PHEROMONEAI_OBJECT_STORE_ACCESS_KEY=minioadmin
PHEROMONEAI_OBJECT_STORE_SECRET_KEY=minioadmin
PHEROMONEAI_OBJECT_STORE_ENDPOINT=localhost:9000
```

## 启动步骤

### 1. 启动基础设施服务

使用 Docker Compose 启动 PostgreSQL、Redis 和 MinIO：

```bash
docker compose up -d
```

验证服务状态：

```bash
docker compose ps
```

### 2. 应用数据库迁移

```bash
export DATABASE_URL="pgx5://pheromoneai:pheromoneai@localhost:5432/pheromoneai?sslmode=disable"
make migrate-up
```

### 3. 构建 Go 二进制文件（可选）

如果需要使用预编译的二进制文件：

```bash
make build
```

或者直接使用 `go run` 运行（推荐开发模式）。

### 4. 安装前端依赖

```bash
cd web
pnpm install
```

### 5. 启动前端服务

```bash
cd web
pnpm dev
```

前端服务将在 `http://localhost:8000` 启动。

### 6. 启动后端服务

#### 方式一：使用预编译二进制文件

```bash
# Admin 服务
PHEROMONEAI_DATABASE_PASSWORD=pheromoneai \
PHEROMONEAI_JWT_SECRET="your_jwt_secret" \
PHEROMONEAI_CRYPTO_ENCRYPTION_KEY="your_encryption_key" \
PHEROMONEAI_AUTH_OIDC_CLIENT_ID="test_client_id" \
PHEROMONEAI_AUTH_OIDC_CLIENT_SECRET="test_client_secret" \
PHEROMONEAI_AUTH_OIDC_REDIRECT_URL="http://localhost:8080/api/auth/callback" \
PHEROMONEAI_OBJECT_STORE_ACCESS_KEY="minioadmin" \
PHEROMONEAI_OBJECT_STORE_SECRET_KEY="minioadmin" \
PHEROMONEAI_OBJECT_STORE_ENDPOINT="localhost:9000" \
./bin/admin

# Gateway 服务
PHEROMONEAI_DATABASE_PASSWORD=pheromoneai \
PHEROMONEAI_JWT_SECRET="your_jwt_secret" \
PHEROMONEAI_CRYPTO_ENCRYPTION_KEY="your_encryption_key" \
PHEROMONEAI_OBJECT_STORE_ACCESS_KEY="minioadmin" \
PHEROMONEAI_OBJECT_STORE_SECRET_KEY="minioadmin" \
PHEROMONEAI_OBJECT_STORE_ENDPOINT="localhost:9000" \
./bin/gateway
```

#### 方式二：使用 go run（推荐）

```bash
# Admin 服务
export PATH="/usr/local/go/bin:$PATH"
export PHEROMONEAI_DATABASE_PASSWORD=pheromoneai
export PHEROMONEAI_JWT_SECRET="your_jwt_secret"
export PHEROMONEAI_CRYPTO_ENCRYPTION_KEY="your_encryption_key"
export PHEROMONEAI_AUTH_OIDC_CLIENT_ID="test_client_id"
export PHEROMONEAI_AUTH_OIDC_CLIENT_SECRET="test_client_secret"
export PHEROMONEAI_AUTH_OIDC_REDIRECT_URL="http://localhost:8080/api/auth/callback"
export PHEROMONEAI_OBJECT_STORE_ACCESS_KEY="minioadmin"
export PHEROMONEAI_OBJECT_STORE_SECRET_KEY="minioadmin"
export PHEROMONEAI_OBJECT_STORE_ENDPOINT="localhost:9000"
go run ./cmd/admin

# Gateway 服务（在另一个终端）
export PATH="/usr/local/go/bin:$PATH"
export PHEROMONEAI_DATABASE_PASSWORD=pheromoneai
export PHEROMONEAI_JWT_SECRET="your_jwt_secret"
export PHEROMONEAI_CRYPTO_ENCRYPTION_KEY="your_encryption_key"
export PHEROMONEAI_OBJECT_STORE_ACCESS_KEY="minioadmin"
export PHEROMONEAI_OBJECT_STORE_SECRET_KEY="minioadmin"
export PHEROMONEAI_OBJECT_STORE_ENDPOINT="localhost:9000"
go run ./cmd/gateway
```

### 7. 启动定时任务服务（可选）

```bash
export PATH="/usr/local/go/bin:$PATH"
export PHEROMONEAI_DATABASE_PASSWORD=pheromoneai
export PHEROMONEAI_JWT_SECRET="your_jwt_secret"
export PHEROMONEAI_CRYPTO_ENCRYPTION_KEY="your_encryption_key"
export PHEROMONEAI_OBJECT_STORE_ACCESS_KEY="minioadmin"
export PHEROMONEAI_OBJECT_STORE_SECRET_KEY="minioadmin"
export PHEROMONEAI_OBJECT_STORE_ENDPOINT="localhost:9000"
go run ./cmd/cronjobs -all
```

## 服务端口

- **前端**: http://localhost:8000
- **Admin API**: http://localhost:8080
- **Gateway API**: http://localhost:8081
- **PostgreSQL**: localhost:5432
- **Redis**: localhost:6379
- **MinIO**: localhost:9000 (API), localhost:9001 (Console)

## 认证说明

### 开发环境默认管理员账户

开发环境已预设管理员账户：

- **用户名**: `admin`
- **密码**: `admin123`

此账户通过数据库迁移 `0017_dev_admin_user` 创建，仅用于本地开发测试。

### 生产环境认证

生产环境没有预设密码，有以下登录方式：

#### 方式一：GitHub OIDC 登录（推荐）

1. 在 GitHub 创建 OAuth App
2. 配置环境变量：
   ```bash
   PHEROMONEAI_AUTH_OIDC_CLIENT_ID=your_client_id
   PHEROMONEAI_AUTH_OIDC_CLIENT_SECRET=your_client_secret
   PHEROMONEAI_AUTH_OIDC_REDIRECT_URL=http://localhost:8080/api/auth/callback
   ```
3. 点击登录页的 GitHub 按钮进行登录

#### 方式二：设置密码后登录

首次登录后可通过 API 设置密码：

```bash
# 设置密码（需要先通过某种方式获得 JWT）
curl -X PATCH http://localhost:8080/api/auth/me \
  -H "Authorization: Bearer <your_jwt>" \
  -H "Content-Type: application/json" \
  -d '{"password": "your_password"}'
```

设置后即可使用用户名密码登录。

## 常见问题

### macOS 安全警告

如果遇到 "Apple无法验证" 的安全警告，可以使用以下命令移除隔离属性：

```bash
# 移除所有二进制文件的隔离属性
xattr -cr bin/

# 或者针对单个文件
xattr -cr bin/admin
```

### 数据库连接失败

确保 Docker Compose 服务正在运行：

```bash
docker compose ps
```

检查 PostgreSQL 是否就绪：

```bash
docker compose exec postgres pg_isready -U pheromoneai -d pheromoneai
```

### MinIO 连接失败

确保 MinIO endpoint 格式正确，不包含 `http://` 前缀：

```bash
PHEROMONEAI_OBJECT_STORE_ENDPOINT=localhost:9000  # 正确
PHEROMONEAI_OBJECT_STORE_ENDPOINT=http://localhost:9000  # 错误
```

### 前端依赖安装失败

确保已安装 pnpm：

```bash
npm install -g pnpm
```

## 停止服务

```bash
# 停止 Docker 服务
docker compose down

# 停止 Go 服务（Ctrl+C）
```

## 开发工具

- **格式化代码**: `make fmt`
- **运行测试**: `make test`
- **代码检查**: `make lint`
- **本地 CI**: `make ci-local`
