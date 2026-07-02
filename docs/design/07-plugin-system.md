# D7. Agent 能力隔离

> 版本：v0.1.0-draft  
> 日期：2026-06-27

## 7.1 设计目标

pheromoneai 需要支持多种业务的 Agent。不同 Agent 需要的能力集合不同：

| Agent | 需要的 Tool | 需要的 Skill | 需要的 MCP |
|-------|:--:|:--:|:--:|
| 内容改写 | web 搜索、文件读写 | content-style, translation | serper (搜索) |
| 客服 | 文件读写 | crm-guide | wecom-bot (通知), zendesk (工单) |
| 审核 | web 搜索 | audit-guidelines | — |

核心需求：

1. **按 Agent 隔离** — 不同 Agent 有不同的 Tool / Skill / MCP，互不干扰
2. **动态配置** — 新增 Skill 或 MCP 不需要重启服务
3. **全局默认** — 每个 Agent 默认继承全局配置，可按需覆盖

## 7.2 配置模型

所有 Agent 能力配置存在数据库中，由 `agents` 表字段管理：

```sql
-- agents 表能力字段
tool_groups     JSONB DEFAULT NULL,    -- null=全部, ["web"]=指定group, []=none
skills          JSONB DEFAULT NULL,    -- null=全部
mcp_servers     JSONB DEFAULT NULL,    -- null=全部
```

| 值 | 含义 |
|----|------|
| `null` | 继承全局所有 |
| `[]`（空列表） | 不启用任何 |
| `["a", "b"]` | 只启用指定的 |

## 7.3 Tool 管理

Tool 是 Go 代码实现的函数，需要在编译时注册。Agent 通过 `tool_groups` 字段选择启用哪些 Tool Group。

```go
// internal/agent/tools.go

type ToolGroup struct {
    Name        string
    Description string
    Tools       []Tool
}

type Tool struct {
    Name        string
    Description string
    Parameters  JSONSchema
    Handler     ToolHandler
}

// 注册全局 Tool Groups
var GlobalToolGroups = map[string]ToolGroup{
    "web": {
        Name: "web",
        Tools: []Tool{
            {Name: "web_search", Handler: webSearchHandler},
            {Name: "fetch_url", Handler: fetchURLHandler},
        },
    },
    "file": {
        Name: "file",
        Tools: []Tool{
            {Name: "read_file", Handler: readFileHandler},
            {Name: "write_file", Handler: writeFileHandler},
        },
    },
}
```

## 7.4 Skill 管理

Skill 是**声明式的能力扩展**，以 Markdown 文件（`SKILL.md`）形式存储，文件头包含 YAML frontmatter（name、description、context 模式等），文件体为 Skill 的系统指令。

pheromoneai 使用 eino `adk/middlewares/skill` 加载 Skill，通过实现 `skill.Backend` 接口（`List/Get` 两个方法）从存储中读取 Skill 文件内容。

`skills_registry` 表存储 Skill 元数据，`storage_url` 字段存储 SKILL.md 文件内容的读取路径（可以是 S3/MinIO 上的对象路径，也可以是数据库 BLOB 路径；具体取决于 Backend 实现，但 Skill 内容本身是纯 Markdown 文本）。

```sql
CREATE TABLE skills_registry (
    skill_id        VARCHAR(64) PRIMARY KEY,
    name            VARCHAR(64) NOT NULL UNIQUE,
    description     TEXT DEFAULT '',
    version         VARCHAR(16) DEFAULT '1.0.0',

    skill_source    VARCHAR(16) NOT NULL,                -- 'builtin' / 'custom' / 'organization'

    -- Skill 内容存储路径（SKILL.md 文件，纯 Markdown + YAML frontmatter）
    storage_url     VARCHAR(1024) NOT NULL,              -- "s3://skills-bucket/skills/content-style/SKILL.md"
    storage_size    BIGINT,
    storage_sha256  VARCHAR(64),

    license         VARCHAR(64),
    compatibility   VARCHAR(500),
    allowed_tools   JSONB DEFAULT '[]',

    enabled         BOOLEAN DEFAULT TRUE,
    created_by      VARCHAR(64),
    created_at      TIMESTAMPTZ DEFAULT NOW(),
    updated_at      TIMESTAMPTZ DEFAULT NOW()
);

CREATE INDEX ix_skills_enabled ON skills_registry (enabled) WHERE enabled = TRUE;
```

Agent ↔ Skill 多对多：

```sql
-- Agent ↔ Skill 多对多
CREATE TABLE agent_skills (
    agent_id    VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    skill_id    VARCHAR(64) NOT NULL REFERENCES skills_registry(skill_id) ON DELETE CASCADE,
    PRIMARY KEY (agent_id, skill_id)
);
```

## 7.5 MCP Server 管理

MCP (Model Context Protocol) Server 提供外部工具集成。配置存在 `mcp_servers` 表，通过 `agent_mcp_servers` 关联到 Agent。

```sql
CREATE TABLE mcp_servers (
    mcp_server_id   VARCHAR(64) PRIMARY KEY,
    name            VARCHAR(128) NOT NULL UNIQUE,
    transport_type  VARCHAR(16) NOT NULL,          -- 'stdio' / 'sse' / 'streamable_http'
    command         VARCHAR(256),                  -- stdio: 命令
    args            JSONB DEFAULT '[]',
    server_url      VARCHAR(512),                  -- SSE/HTTP: URL
    headers         JSONB DEFAULT '{}',
    enabled         BOOLEAN DEFAULT TRUE
);

-- Agent ↔ MCP 多对多
CREATE TABLE agent_mcp_servers (
    agent_id        VARCHAR(64) NOT NULL REFERENCES agents(agent_id) ON DELETE CASCADE,
    mcp_server_id   VARCHAR(64) NOT NULL REFERENCES mcp_servers(mcp_server_id) ON DELETE CASCADE,
    override_config JSONB DEFAULT NULL,             -- 按 Agent 覆盖 MCP 参数
    PRIMARY KEY (agent_id, mcp_server_id)
);
```

## 7.6 Worker 加载流程

```go
// internal/agent/config.go

type AgentCapabilities struct {
    Tools      []Tool
    Skills     []Skill
    MCPServers []MCPServerConfig
}

func LoadCapabilities(ctx context.Context, agentID string) (*AgentCapabilities, error) {
    // 1. 查 agents 表获取 tool_groups / skills / mcp_servers 字段
    agent := store.GetAgent(ctx, agentID)
    
    // 2. 按 tool_groups 过滤 Tool（null = 全部）
    tools := filterByGroups(GlobalToolGroups, agent.ToolGroups)
    
    // 3. 按 skills 字段加载 Skill（null = 全部）
    skills := store.GetAgentSkills(ctx, agentID)
    
    // 4. 按 mcp_servers 字段加载 MCP（null = 全部）
    mcpServers := store.GetAgentMCPServers(ctx, agentID)
    
    return &AgentCapabilities{
        Tools:      tools,
        Skills:     skills,
        MCPServers: mcpServers,
    }, nil
}
```

## 7.7 动态热加载

Skill 和 MCP 配置变更后，Worker 在下一个 Run 加载时自动生效，无需重启。Tool 需要改代码编译，但启用/禁用可以通过 `tool_groups` 字段动态切换。

## 7.8 设计原则

- **配置驱动而非插件系统**：通过数据表字段声明式配置 Agent 能力，而非运行时动态加载代码
- **全局默认 + 按需覆盖**：新 Agent 继承全局配置，特殊需求按 Agent 覆盖
- **能力注册表**：Skill 和 MCP 有全局注册表（`skills_registry` / `mcp_servers`），Agent 从注册表中选择
- **Skill = Markdown 文件**：Skill 内容是纯文本（SKILL.md），不是可执行代码或二进制包，通过 eino `adk/middlewares/skill` Backend 接口加载
