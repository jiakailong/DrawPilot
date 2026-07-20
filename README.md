<div align="center">

# DrawPilot

**面向业务流程与架构设计的 AI 驱动 Draw.io 智能绘图平台**

自然语言描述需求，生成并持续编辑可二次编辑的 Draw.io XML。

</div>

## 项目概览

DrawPilot 将绘图任务拆为需求理解、图形生成、质量审查和画布更新等可追踪步骤。它适用于业务流程图、系统架构图和调用链路图：用户可以先生成初稿，再携带当前画布继续增删节点、调整连线与样式。

项目提供完整的本地开发链路：Go 后端、Next.js 工作台、Docker 中间件、JWT 登录和可选的个人知识库 RAG。模型层使用 OpenAI-compatible Chat Completions 协议，可接入符合该协议的模型服务。

## 核心能力

- **工作流编排**：以版本化 YAML 描述组合规则树，支持 `Sequential`、`Parallel`、`Loop`、`Condition` 等节点；Google ADK v2 将定义编译为执行图，并记录每次 Run 的工作流版本。
- **意图路由与多智能体协作**：关键词预筛、Eino LLM 意图识别和置信度路由，为生成、编辑、检索和复杂流程图选择受控执行链路；复杂任务采用 Plan–Execute–Replan。
- **上下文与画布状态**：责任链在节点间传递会话状态和中间产物；Draw.io XML/`DiagramSpec` 通过版本控制避免并发覆盖。
- **工具与治理**：本地 Prompt/Draw.io XML Skill 按配置加载；可选 SSE MCP（例如搜索）扩展外部知识；Plugin Hook 统一处理日志与敏感词策略。
- **个人知识库 RAG（可选）**：支持 PDF、DOCX、Markdown 上传，异步切片和索引；MySQL ngram 全文检索与 Qdrant 向量检索双路召回，经 RRF 融合与远程 Reranker 重排，JWT Scope 实现用户级隔离。
- **认证与会话**：EdDSA JWT Access Token、HttpOnly 刷新 Cookie、MySQL 刷新会话轮换；浏览器不持久化 Access Token。

## 架构

```mermaid
flowchart LR
  U[用户] --> W[Next.js 工作台]
  W -->|/api/v1 同源代理| H[Gin HTTP API]
  H --> A[认证与访问控制]
  H --> R[意图路由]
  R --> G[Google ADK v2 工作流]
  G --> E[Eino 意图/模型能力]
  G --> T[本地 Skill / MCP 工具]
  G --> D[Draw.io XML / DiagramSpec]
  D --> W
  H --> M[(MySQL)]
  H --> C[(Redis Streams)]
  H --> K[知识库服务]
  K --> O[(MinIO)]
  K --> Q[(Qdrant)]
  K --> X[Embedding / Reranker API]
```

| 组件 | 主要职责 |
| --- | --- |
| Gin + GORM | HTTP API、认证中间件、业务持久化与事务 |
| Google ADK v2 | 将 YAML 规则树编译并执行为受控 Agent 工作流 |
| Eino | 意图识别、模型调用与链路组装 |
| MySQL + Redis | 用户/会话/工作流审计、RAG 元数据；Redis Streams 热事件回放 |
| MinIO + Qdrant | 原始文档存储与向量召回 |
| Next.js + react-drawio | 登录、知识库管理、对话式绘图和可编辑画布 |

## 快速开始

### 依赖

- Go `1.25.6+`
- Node.js `20.9+` 与 npm
- Docker Compose（推荐，用于 MySQL、Redis、MinIO、Qdrant）
- 一个 OpenAI-compatible Chat Completions 服务
- 浏览器可访问 `https://embed.diagrams.net`

### 1. 准备本地配置

```bash
git clone <your-github-repository-url> DrawPilot
cd DrawPilot
cp .env.example .env
cp frontend/.env.local.example frontend/.env.local
```

在 `.env` 填入实际模型配置

```dotenv
OPENAI_BASE_URL=https://api.example.com/
OPENAI_COMPLETIONS_PATH=v1/chat/completions
OPENAI_API_KEY=replace-with-your-api-key
OPENAI_MODEL=your-model-name
```

### 2. 启动本地中间件并启用认证

```bash
docker compose -f deployments/docker-compose.yml up -d mysql redis minio qdrant
docker compose -f deployments/docker-compose.yml ps
```

在 `.env` 中设置以下选项：

```dotenv
MYSQL_REQUIRED=true
REDIS_REQUIRED=true
AUTH_ENABLED=true
AUTH_COOKIE_SECURE=false
```

认证还需要 Base64 编码的原始 Ed25519 私钥（64 字节）和公钥（32 字节）。

```dotenv
AUTH_ED25519_PRIVATE_KEY=<base64-raw-private-key>
AUTH_ED25519_PUBLIC_KEY=<base64-raw-public-key>
```

> Docker Compose 的账号密码是**仅限本机开发**的默认值；部署到共享或生产环境前必须替换，并将端口、TLS、密钥交给基础设施配置管理。

### 3. 启动后端

```bash
go mod download
go run ./cmd/server -env .env -config configs/application.yaml
```

确认服务就绪：

```bash
curl http://127.0.0.1:8091/healthz
```

### 4. 启动前端

```bash
cd frontend
npm ci
npm run dev
```

访问 `http://localhost:3000`，注册账号后即可开始绘图。

## 启用个人知识库 RAG

先启动上一步的四个中间件，然后在本地 `.env` 配置：

```dotenv
RAG_ENABLED=true
RAG_CONSENT_REQUIRED=true

RAG_EMBEDDING_BASE_URL=https://embedding.example.com
RAG_EMBEDDING_API_KEY=replace-with-embedding-key
RAG_EMBEDDING_MODEL=your-embedding-model

RAG_RERANKER_BASE_URL=https://rerank.example.com
RAG_RERANKER_API_KEY=replace-with-reranker-key
RAG_RERANKER_MODEL=your-reranker-model
```

`QDRANT_DIMENSION` 必须与 Embedding 模型输出维度一致。启用后，用户在知识库页面创建个人知识库并上传 PDF、DOCX 或 Markdown；文档入库异步执行，检索结果包含可追溯的片段来源。


## 常用接口

所有业务接口以 `/api/v1` 开头；启用认证后，除登录/注册/刷新外均需要 `Authorization: Bearer <access-token>`。

| 接口 | 说明 |
| --- | --- |
| `GET /healthz` | 健康检查 |
| `POST /api/v1/auth/register` | 注册并登录，设置 HttpOnly 刷新 Cookie |
| `POST /api/v1/auth/login` / `refresh` / `logout` | 登录、轮换 Access Token、登出 |
| `GET /api/v1/query_ai_agent_config_list` | 获取可用 Agent 配置 |
| `POST /api/v1/chat_stream` | SSE 流式执行 Agent 与返回最终结果 |
| `POST /api/v1/drawing/react` | ReAct 增量编辑入口 |
| `POST /api/v1/drawing/plan` | Plan–Execute–Replan 复杂绘图入口 |
| `/api/v1/knowledge-bases` | 个人知识库创建、上传、文档管理和检索 |

## 项目结构

```text
cmd/server/                 应用入口
configs/                    应用、Agent、工作流与本地 Skill 配置
deployments/                Dockerfile、Compose 与中间件配置
internal/domain/            领域模型和端口定义
internal/app/               编排、认证、知识库等应用服务
internal/infrastructure/    ADK、模型、MySQL、Redis、MinIO、Qdrant 适配器
internal/trigger/http/      Gin 路由、Handler 和中间件
frontend/                   Next.js + react-drawio 工作台
```

## 开发与验证

```bash
# 后端
go test ./...
go build ./cmd/server

# 前端
cd frontend
npm test
npm run build
```
