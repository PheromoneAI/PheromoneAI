# PheromoneAI - AI Assistant Guide

This document helps AI assistants understand the PheromoneAI codebase structure, conventions, and development workflow.

## Project Overview

PheromoneAI is a multi-agent collaboration platform with multi-tenant (Team) support. It uses a GitHub-like Team → Agent two-layer model for organizing AI agents.

### Key Concepts

- **Team**: Organizational container for agents (like GitHub Organization)
- **Agent**: AI agent with persona, skills, tools, and model configuration (like GitHub Repository)
- **A2A Protocol**: Agent-to-Agent communication protocol for discovery and invocation
- **RBAC**: Two-layer role-based access control (Team-level + Agent-level)
- **Gateway/Worker Separation**: Gateway handles API requests, Worker executes agent logic

## Architecture

### Four Independent Binaries

| Binary | Port | Responsibility | Auth |
|--------|:----:|----------------|------|
| `admin` | 8080 | Management API (Team/Agent/Skill/Credentials/Evaluation/Sandbox) | JWT (OIDC) |
| `gateway` | 8081 | External API (`/api/v1/*`, `/a2a/*`, `/share/*`, MCP callbacks) | Bearer/HMAC/Service Token |
| `worker` | 8090 | eino execution engine, no business HTTP | — |
| `cronjobs` | — | K8s CronJob triggered scheduled tasks | — |

### Directory Structure

```
pheromoneai/
├── cmd/              # Binary entry points (admin/gateway/worker/cronjobs)
├── internal/         # Private implementation packages (compiler enforced)
│   ├── admin/        # Admin API handlers
│   ├── agent/        # Agent management logic
│   ├── a2a/          # Agent-to-Agent protocol
│   ├── auth/         # Authentication (OIDC, JWT)
│   ├── config/       # Configuration loading
│   ├── crypto/       # Encryption (AES-256-GCM)
│   ├── model/        # LLM model management
│   ├── rbac/         # Role-based access control
│   ├── store/        # Database abstraction
│   ├── team/         # Team management
│   └── worker/       # Worker execution logic
├── pkg/              # Public packages (version, etc.)
├── configs/          # Configuration templates (YAML)
├── migrations/       # SQL migration scripts
├── web/              # React frontend (Ant Design Pro + Umi 4)
├── docs/             # Design documents and requirements
└── openspec/         # Spec-driven workflow (change proposals)
```

## Technology Stack

- **Backend**: Go 1.26+, Gin web framework
- **Agent Engine**: [eino](https://github.com/cloudwego/eino) (library dependency)
- **Frontend**: React 19, TypeScript, Ant Design Pro V6, Umi 4
- **Database**: PostgreSQL 16 with pgvector extension
- **Cache/Event Bus**: Redis 7 (Stream + Pub/Sub)
- **Deployment**: Kubernetes + Helm
- **Monitoring**: Prometheus + Grafana + Loki

## Development Workflow

### Building

```bash
make tools      # Install development tools (first time)
make build      # Build all binaries to bin/
make lint       # Run static analysis
make test       # Run unit tests
make integration-test  # Run integration tests (requires Docker)
```

### Frontend

```bash
make web-install    # Install dependencies (pnpm)
make web-dev        # Start dev server on :8000
make web-build      # Production build
make web-lint       # ESLint
make web-typecheck  # TypeScript type check
```

### Configuration

Configuration layers (low to high priority):
1. `configs/default.yaml`
2. `configs/{PHEROMONEAI_ENV}.yaml`
3. `PHEROMONEAI_*` environment variables
4. `--config <path>` (explicit config file)

**Important**: Secrets (DB password, JWT secret, encryption keys) MUST come from environment variables only.

### Database Migrations

```bash
make migrate-up      # Apply migrations
make migrate-down    # Rollback migrations
make migrate-create  # Create new migration
```

## Code Conventions

### Go Code

- **Package naming**: Lowercase, single word when possible
- **File naming**: `snake_case.go`
- **Imports**: Grouped (stdlib, third-party, internal)
- **Comments**: Only for non-obvious WHY, not WHAT
- **Public APIs**: Must have godoc comments
- **Logging**: Use structured logging with `slog`, no `fmt.Printf`

### Commit Messages

Follow [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>(<scope>): <subject>

<body (optional)

<footer (optional)
```

Types: `feat`, `fix`, `chore`, `docs`, `refactor`, `test`, `build`, `ci`, `perf`

Scopes: `admin`, `gateway`, `worker`, `cronjobs`, `web`, `schema`

Examples:
- `feat(admin): add Team CRUD and member management`
- `fix(gateway): fix SSE reconnect Last-Event-ID parsing`
- `chore(build): upgrade golangci-lint to v1.63.4`

### Branch Naming

- `feature/` - New features (e.g., `feature/add-agent-crud`)
- `bugfix/` - Bug fixes (e.g., `bugfix/fix-sse-reconnect`)
- `hotfix/` - Emergency production fixes
- `chore/` - Build/dependency/documentation changes

## Key Patterns

### RBAC Middleware

Two-layer RBAC for protected routes:

```go
// Team-level role check
RequireTeamRole("owner", "admin", "member")

// Agent-level role check
RequireAgentRole("admin", "write", "read")
```

Roles:
- **Platform Admin**: Full access (bypasses DB checks)
- **Team Owner**: Full access to team and all its agents
- **Team Admin**: Admin access to team, explicit agent permissions
- **Team Member**: Member access to team, explicit agent permissions
- **Agent roles**: admin/write/read per agent

### Error Handling

Use `pkg/httperr` for HTTP errors:

```go
return httperr.Error(http.StatusNotFound, "agent_not_found")
return httperr.Errorf(http.StatusConflict, "agent_name_taken", name)
```

### Configuration Access

```go
cfg := config.Load()
dbHost := cfg.Database.Host
jwtSecret := os.Getenv("PHEROMONEAI_JWT_SECRET")  // Secrets from env only
```

### Database Queries

Use sqlc-generated code in `internal/store/pg/gen/`. Write raw SQL in `.sql` files, run `make sqlc` to generate Go code.

## Important Files

- [`openspec/project.md`](openspec/project.md) - Project context, tech stack, architecture
- [`openspec/ARCHITECTURE.md`](openspec/ARCHITECTURE.md) - Detailed architecture and routing
- [`docs/README.md`](docs/README.md) - Documentation index
- [`docs/api.md`](docs/api.md) - API endpoint documentation
- [`CONTRIBUTING.md`](CONTRIBUTING.md) - Contribution guidelines
- [`configs/default.yaml`](configs/default.yaml) - Default configuration template

## Common Tasks

### Adding a New API Endpoint

1. Add route in appropriate `cmd/*/main.go`
2. Create handler in `internal/*/handler/`
3. Add RBAC middleware if needed
4. Update `docs/api.md`
5. Add tests

### Adding a New Database Table

1. Create migration in `migrations/`
2. Run `make migrate-create`
3. Add SQL queries to `internal/store/pg/queries/`
4. Run `make sqlc` to generate Go code
5. Update `docs/design/08-database-schema.md`

### Adding a New Configuration Field

1. Add field to `internal/config/config.go`
2. Add default value to `configs/default.yaml`
3. If it's a secret, add to `configs/.env.example`
4. Update `docs/operations.md`

## Testing

### Unit Tests

```bash
make test  # Run all unit tests
```

### Integration Tests

```bash
make integration-test  # Requires Docker for PG/Redis
```

### Test Conventions

- Test files: `*_test.go`
- Test functions: `Test<FunctionName>`
- Table-driven tests for multiple cases
- Use `test/dbtest/dbtest.go` for database test helpers

## Spec-Driven Workflow

PheromoneAI uses OpenSpec for change proposals:

```bash
openspec list                    # List changes
openspec validate <id>          # Validate a change
openspec archive <id>           # Archive completed change
```

See [`openspec/HANDOFF.md`](openspec/HANDOFF.md) for the standard workflow.

## Common Gotchas

1. **Secrets in YAML**: Never put secrets in YAML files - they trigger WARN at startup
2. **Agent Name Scope**: Agent names are unique within a Team, not globally
3. **RBAC Cache**: RBAC has 30s LRU cache - invalidate after member changes
4. **Soft Delete**: Most deletions are soft (set `deleted_at`), physical cleanup after 30 days
5. **Gateway/Worker Separation**: Gateway doesn't execute, Worker doesn't handle HTTP
6. **Advisory Lock**: Worker uses PG Advisory Lock for task queue - don't bypass
7. **eino Tables**: eino manages its own tables (checkpoints, etc.) - don't add DDL for them

## Debugging Tips

1. Check logs with structured logging fields
2. Use `make integration-test` for end-to-end testing
3. Enable debug logging: `PHEROMONEAI_LOGGING_LEVEL=debug`
4. Check RBAC cache if permission issues occur
5. Verify configuration loading with `--version` flag

## Performance Considerations

- Database queries use connection pooling (default 25 max)
- Redis used for caching and pub/sub (Stream for persistence)
- Worker concurrency configurable (default 4)
- RBAC cached with 30s TTL
- Agent capabilities cached with 60s TTL

## Security Notes

- All secrets encrypted with AES-256-GCM
- JWT tokens for admin API (24h TTL)
- AK/SK + Bearer tokens for external API
- OIDC for authentication (supports multiple providers)
- CORS configured per environment
- Trusted proxies must be explicitly configured in production

## Getting Help

- Check [`docs/`](docs/) for design documents
- Check [`docs/runbook/`](docs/runbook/) for troubleshooting
- Check [`openspec/changes/`](openspec/changes/) for ongoing changes
- Review existing code patterns in `internal/`
