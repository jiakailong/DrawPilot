// Package bootstrap wires application config, armory assembly, chat service,
// and Gin HTTP routes into a single runnable engine.
package bootstrap

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	authapp "drawpilot/internal/app/auth"
	"drawpilot/internal/app/config"
	drawingapp "drawpilot/internal/app/drawing"
	knowledgeapp "drawpilot/internal/app/knowledge"
	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/agent/service/armory"
	"drawpilot/internal/domain/agent/service/armory/factory"
	"drawpilot/internal/domain/agent/service/chat"
	domainauth "drawpilot/internal/domain/auth"
	domainknowledge "drawpilot/internal/domain/knowledge"
	domainorchestration "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/domain/routing"
	domaintool "drawpilot/internal/domain/tool"
	"drawpilot/internal/domain/workflow"
	"drawpilot/internal/infrastructure/adk"
	"drawpilot/internal/infrastructure/adkv2"
	"drawpilot/internal/infrastructure/ai"
	authinfra "drawpilot/internal/infrastructure/auth"
	"drawpilot/internal/infrastructure/cache"
	"drawpilot/internal/infrastructure/diagram"
	"drawpilot/internal/infrastructure/eino"
	knowledgeinfra "drawpilot/internal/infrastructure/knowledge"
	"drawpilot/internal/infrastructure/mcp"
	orchestrationinfra "drawpilot/internal/infrastructure/orchestration"
	"drawpilot/internal/infrastructure/persistence"
	"drawpilot/internal/infrastructure/react"
	"drawpilot/internal/infrastructure/runtime"
	httptrigger "drawpilot/internal/trigger/http"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type Engine struct {
	Application    config.Application
	Router         *gin.Engine
	ChatService    *chat.Service
	Registry       ports.AgentRegistry
	Sessions       ports.SessionStore
	Workflows      *workflow.Registry
	ToolGateway    *domaintool.Gateway
	Database       *gorm.DB
	Redis          *redis.Client
	RunRecorder    ports.RunRecorder
	Drawing        *drawingapp.Service
	ComplexDrawing *drawingapp.ComplexService
	Logger         *zap.Logger
	AuthService    *authapp.Service
	Knowledge      *knowledgeapp.Service
}

func Build(ctx context.Context, appCfg config.Application, logger *zap.Logger) (*Engine, error) {
	tables, err := loadAgentTables(appCfg.Agent.ConfigPaths)
	if err != nil {
		return nil, err
	}
	if len(tables) == 0 {
		return nil, fmt.Errorf("no agent tables loaded; configure agent.config-paths")
	}

	llmTimeout, err := appCfg.LLM.RequestTimeoutDuration()
	if err != nil {
		return nil, err
	}
	database, err := persistence.OpenMySQL(persistence.MySQLConfig{Required: appCfg.Database.Required, DSN: appCfg.Database.DSN})
	if err != nil {
		if appCfg.Database.Required {
			return nil, err
		}
		if logger != nil {
			logger.Warn("mysql unavailable; durable run recording disabled", zap.Error(err))
		}
		database = nil
	}
	var authService *authapp.Service
	var accessIssuer domainauth.AccessIssuer
	var authSessions *persistence.AuthRepository
	if appCfg.Auth.Enabled {
		authService, accessIssuer, authSessions, err = buildAuthComponents(appCfg.Auth, database)
		if err != nil {
			return nil, err
		}
	}
	redisClient, err := cache.OpenRedis(cache.RedisConfig{Required: appCfg.Redis.Required, Addr: appCfg.Redis.Addr, Password: appCfg.Redis.Password, DB: appCfg.Redis.DB})
	if err != nil {
		if appCfg.Redis.Required {
			return nil, err
		}
		if logger != nil {
			logger.Warn("redis unavailable; hot run-event stream disabled", zap.Error(err))
		}
		redisClient = nil
	}
	var recorder ports.RunRecorder
	if database != nil {
		recorder, err = runtime.NewRecorder(database, redisClient)
		if err != nil {
			return nil, err
		}
	}
	var knowledgeService *knowledgeapp.Service
	var knowledgeCatalog *persistence.KnowledgeRepository
	var knowledgeRetriever domainknowledge.Retriever
	var knowledgeVectors domainknowledge.VectorStore
	var knowledgeObjects knowledgeapp.ObjectStore
	var knowledgeEnricher chat.ContextEnricher
	if appCfg.RAG.Enabled {
		if database == nil || redisClient == nil {
			return nil, fmt.Errorf("mysql and redis are required when rag is enabled")
		}
		var worker *knowledgeinfra.Worker
		knowledgeService, knowledgeCatalog, knowledgeRetriever, knowledgeVectors, knowledgeObjects, worker, err = buildRAGComponents(ctx, appCfg.RAG, database, redisClient)
		if err != nil {
			return nil, err
		}
		retrievalGraph, err := eino.NewRetrievalGraph(knowledgeRetriever)
		if err != nil {
			return nil, err
		}
		knowledgeEnricher = retrievalGraph
		go runKnowledgeWorker(ctx, worker, logger)
	}

	registry := ports.NewInMemoryAgentRegistry()
	sessions := ports.NewInMemorySessionStore()
	workflows := workflow.NewRegistry()
	for tableName, table := range tables {
		for _, definition := range table.Module.WorkflowDefinitions {
			if _, err := workflows.Publish(definition); err != nil {
				return nil, fmt.Errorf("publish workflow from agent table %q: %w", tableName, err)
			}
		}
	}

	modelProvider := ai.NewEinoProvider().WithRequestTimeout(llmTimeout)
	diagramEngine := diagram.NewEngine()
	toolDefinitions := diagram.NewLocalToolDefinitions(diagramEngine)
	// Keep the capability registered even when RAG is disabled. In that mode
	// its definition is disabled at the gateway boundary, so the model cannot
	// accidentally turn a missing private knowledge service into an open tool.
	toolDefinitions = append(toolDefinitions, knowledgeinfra.NewSearchTool(knowledgeRetriever))
	localToolNames := []string{
		"prompt.optimize",
		"diagram.generate",
		"diagram.apply_patch",
		"diagram.validate",
		"knowledge.search",
	}
	discoveredToolNames := make([]string, 0)
	if baidu := appCfg.Tools.BaiduSearch; baidu.Enabled {
		remoteDefinitions, err := mcp.DiscoverDefinitions(
			ctx,
			mcp.NewSSEClient(baidu.BaseURI, baidu.SSEEndpoint, baidu.RequestTimeout),
			"baidu-search",
			baidu.AllowedTools,
		)
		if err != nil {
			return nil, fmt.Errorf("discover Baidu Search MCP tools: %w", err)
		}
		for _, definition := range remoteDefinitions {
			localToolNames = append(localToolNames, definition.ID)
			discoveredToolNames = append(discoveredToolNames, definition.ID)
		}
		toolDefinitions = append(toolDefinitions, remoteDefinitions...)
	}
	// Remote MCP tools have already passed the application-level endpoint and
	// allow-list checks above. Publish their stable gateway IDs to the model's
	// local-tool declaration list so discovery is an executable capability,
	// rather than an unused ToolGateway registration. Eino maps the expressive
	// internal IDs to OpenAI-compatible function names at the wire boundary.
	exposeDiscoveredGatewayTools(tables, discoveredToolNames)
	toolGateway := domaintool.NewGateway(toolDefinitions)
	toolRouter := ai.NewMCPToolRouter()
	mcpFactory := ai.NewToolFactory(toolRouter)
	mcpFactory.UseLocalTools(ai.NewGatewayTools(toolGateway, localToolNames...))
	skillFactory := ai.NewSkillFactory()
	runtimeMode, err := appCfg.Agent.RuntimeMode()
	if err != nil {
		return nil, err
	}
	var agentFactory ports.AgentFactory
	var runnerFactory ports.RunnerFactory
	switch runtimeMode {
	case config.AgentRuntimeLegacy:
		factory := adk.NewFactory(
			adk.WithLogger(logger),
			adk.WithSensitiveTerms(appCfg.Policy.SensitiveTerms()),
		)
		factory.UseToolRouter(toolRouter)
		agentFactory, runnerFactory = factory, factory
	case config.AgentRuntimeADKv2:
		factory := adkv2.NewFactory(
			adkv2.WithLogger(logger),
			adkv2.WithSensitiveTerms(appCfg.Policy.SensitiveTerms()),
		)
		factory.UseToolRouter(toolRouter)
		agentFactory, runnerFactory = factory, factory
	default:
		return nil, fmt.Errorf("unsupported agent runtime %q", runtimeMode)
	}

	armoryFactory := factory.NewDefaultFactory(modelProvider, mcpFactory, skillFactory, agentFactory, runnerFactory, registry)
	armoryService := armory.NewService(armoryFactory.ArmoryStrategyHandler())

	if err := armoryService.AcceptArmoryAgents(ctx, tables); err != nil {
		return nil, fmt.Errorf("armory assembly: %w", err)
	}
	canvasStore, err := canvasStateStoreFor(database)
	if err != nil {
		return nil, err
	}
	drawingService, drawingGraph, drawingChatModel, err := buildDrawingService(ctx, tables, modelProvider, diagramEngine, canvasStore)
	if err != nil {
		return nil, err
	}
	complexDrawingService, err := buildComplexDrawingService(drawingChatModel, drawingGraph, diagramEngine, canvasStore)
	if err != nil {
		return nil, err
	}

	routeClassifier, err := eino.NewWorkflowRouteClassifier(drawingChatModel)
	if err != nil {
		return nil, err
	}
	workflowPlanner, err := eino.NewWorkflowPlanner(drawingChatModel)
	if err != nil {
		return nil, err
	}
	executorCatalog, err := buildWorkflowExecutorCatalog(registry, drawingService, complexDrawingService)
	if err != nil {
		return nil, err
	}
	chatOptions := make([]chat.Option, 0, 2)
	if recorder != nil {
		chatOptions = append(chatOptions, chat.WithRunRecorder(recorder))
	}
	chatOptions = append(chatOptions, chat.WithWorkflowRouting(
		routing.NewChainClassifier(routing.KeywordClassifier{}, routeClassifier),
		routing.NewSelector(0.8),
		executorCatalog,
	))
	chatOptions = append(chatOptions, chat.WithDynamicWorkflowPlanning(workflowPlanner))
	if knowledgeEnricher != nil {
		chatOptions = append(chatOptions, chat.WithContextEnricher(knowledgeEnricher))
	}
	chatService := chat.NewService(registry, sessions, chatOptions...)

	router := newRouter(appCfg.App.Env)
	if authService != nil {
		router.Use(httptrigger.RequireIdentity(accessIssuer, authSessions))
		httptrigger.RegisterAuthRoutes(router, authService, appCfg.Auth.CookieSecure)
	}
	httptrigger.RegisterAgentRoutes(router, chatService)
	httptrigger.RegisterDrawingRoutesWithKnowledge(router, drawingService, knowledgeEnricher)
	httptrigger.RegisterComplexDrawingRoutesWithKnowledge(router, complexDrawingService, knowledgeEnricher)
	if knowledgeService != nil {
		httptrigger.RegisterKnowledgeRoutes(router, knowledgeService, knowledgeCatalog, knowledgeRetriever, knowledgeVectors, knowledgeObjects)
	}
	if recorder, ok := recorder.(ports.RunEventReader); ok {
		httptrigger.RegisterRunEventRoutes(router, recorder)
	}

	if logger != nil {
		logger.Info("agents registered", zap.Int("count", len(registry.List())), zap.String("agent_runtime", runtimeMode), zap.Duration("llm_request_timeout", llmTimeout))
	}

	return &Engine{
		Application:    appCfg,
		Router:         router,
		ChatService:    chatService,
		Registry:       registry,
		Sessions:       sessions,
		Workflows:      workflows,
		ToolGateway:    toolGateway,
		Database:       database,
		Redis:          redisClient,
		RunRecorder:    recorder,
		Drawing:        drawingService,
		ComplexDrawing: complexDrawingService,
		Logger:         logger,
		AuthService:    authService,
		Knowledge:      knowledgeService,
	}, nil
}

func buildRAGComponents(ctx context.Context, rag config.RAGSection, database *gorm.DB, redisClient *redis.Client) (*knowledgeapp.Service, *persistence.KnowledgeRepository, domainknowledge.Retriever, domainknowledge.VectorStore, knowledgeapp.ObjectStore, *knowledgeinfra.Worker, error) {
	repository, err := persistence.NewKnowledgeRepository(database)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	objects, err := knowledgeinfra.NewMinIOStore(rag.MinIO)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	queue, err := knowledgeinfra.NewRedisStreamQueue(redisClient, "drawpilot-indexer")
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	service, err := knowledgeapp.NewService(repository, objects, queue)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	embedder, err := knowledgeinfra.NewRemoteEmbedder(rag.Embedding, rag.Qdrant.Dimension, nil)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	vectors, err := knowledgeinfra.NewQdrantStore(rag.Qdrant, nil)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	lexical, err := knowledgeinfra.NewMySQLLexicalStore(database)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	reranker, err := knowledgeinfra.NewRemoteReranker(rag.Reranker, nil)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	retriever, err := knowledgeinfra.NewHybridRetriever(embedder, lexical, vectors, reranker)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	processor, err := knowledgeinfra.NewIndexProcessor(repository, objects, []knowledgeinfra.Extractor{knowledgeinfra.NewPDFExtractor(), knowledgeinfra.NewDOCXExtractor(100 << 20), knowledgeinfra.NewMarkdownExtractor()}, embedder, vectors, knowledgeinfra.ChunkingConfig{ChildMinChars: rag.Chunking.ChildMinChars, ChildMaxChars: rag.Chunking.ChildMaxChars, OverlapChars: rag.Chunking.OverlapChars, ParentMaxChars: rag.Chunking.ParentMaxChars})
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	worker, err := knowledgeinfra.NewWorker(queue, repository, processor)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	if err := requeuePendingKnowledgeJobs(ctx, repository, queue); err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	return service, repository, retriever, vectors, objects, worker, nil
}

type pendingKnowledgeJobSource interface {
	ListPendingIngestionJobIDs(context.Context, int) ([]string, error)
}

func requeuePendingKnowledgeJobs(ctx context.Context, source pendingKnowledgeJobSource, queue interface {
	Enqueue(context.Context, string) error
}) error {
	if source == nil || queue == nil {
		return fmt.Errorf("pending knowledge job source and queue are required")
	}
	ids, err := source.ListPendingIngestionJobIDs(ctx, 1000)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := queue.Enqueue(ctx, id); err != nil {
			return fmt.Errorf("requeue pending knowledge job: %w", err)
		}
	}
	return nil
}

func runKnowledgeWorker(ctx context.Context, worker *knowledgeinfra.Worker, logger *zap.Logger) {
	for {
		if ctx.Err() != nil {
			return
		}
		err := worker.RunOne(ctx)
		if err == nil {
			continue
		}
		if err == knowledgeinfra.ErrQueueEmpty {
			continue
		}
		if logger != nil {
			logger.Warn("knowledge ingestion worker failed", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func buildAuthComponents(authConfig config.AuthSection, database *gorm.DB) (*authapp.Service, domainauth.AccessIssuer, *persistence.AuthRepository, error) {
	if !authConfig.Enabled {
		return nil, nil, nil, nil
	}
	if database == nil {
		return nil, nil, nil, fmt.Errorf("mysql database is required when authentication is enabled")
	}
	privateKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(authConfig.Ed25519PrivateKey))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("decode auth Ed25519 private key: %w", err)
	}
	publicKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(authConfig.Ed25519PublicKey))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("decode auth Ed25519 public key: %w", err)
	}
	accessTTL, err := authConfig.AccessTTLDuration()
	if err != nil {
		return nil, nil, nil, err
	}
	refreshTTL, err := authConfig.RefreshTTLDuration()
	if err != nil {
		return nil, nil, nil, err
	}
	issuer, err := authinfra.NewIssuer(ed25519.PrivateKey(privateKey), ed25519.PublicKey(publicKey), authConfig.Issuer, authConfig.Audience, accessTTL)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("build auth access issuer: %w", err)
	}
	repository, err := persistence.NewAuthRepository(database)
	if err != nil {
		return nil, nil, nil, err
	}
	service, err := authapp.NewService(repository, repository, issuer, persistence.Argon2PasswordHasher{}, accessTTL, refreshTTL)
	if err != nil {
		return nil, nil, nil, err
	}
	return service, issuer, repository, nil
}

// buildWorkflowExecutorCatalog keeps every executable target explicitly
// allow-listed. ADK v2 entries originate from versioned definitions assembled
// by Armory; the two drawing executors are application services with fixed
// identities enforced by configuration validation.
func buildWorkflowExecutorCatalog(registry ports.AgentRegistry, drawingService *drawingapp.Service, complexDrawingService *drawingapp.ComplexService) (*ports.StaticExecutorCatalog, error) {
	catalog := ports.NewStaticExecutorCatalog()
	if registry != nil {
		for _, registered := range registry.List() {
			for _, runtime := range registered.WorkflowRuntimes {
				if runtime.Runner != nil {
					catalog.Register(chat.NewRunnerExecutor(runtime.Binding, runtime.Runner))
				}
			}
			if registered.Runner != nil && strings.TrimSpace(registered.DefaultWorkflow.ID) != "" {
				catalog.Register(chat.NewRunnerExecutor(registered.DefaultWorkflow, registered.Runner))
			}
		}
	}
	reactExecutor, err := drawingapp.NewReActExecutor(routing.WorkflowRef{
		ID: "drawpilot-react", Version: "v1", Executor: "react",
	}, drawingService)
	if err != nil {
		return nil, err
	}
	complexExecutor, err := drawingapp.NewComplexExecutor(routing.WorkflowRef{
		ID: "drawpilot-plan-execute-replan", Version: "v1", Executor: "plan_execute_replan",
	}, complexDrawingService)
	if err != nil {
		return nil, err
	}
	catalog.Register(reactExecutor)
	catalog.Register(complexExecutor)
	return catalog, nil
}

func exposeDiscoveredGatewayTools(tables map[string]model.AiAgentConfigTable, names []string) {
	if len(tables) == 0 || len(names) == 0 {
		return
	}
	unique := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			unique[name] = struct{}{}
		}
	}
	if len(unique) == 0 {
		return
	}
	ordered := make([]string, 0, len(unique))
	for name := range unique {
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	for tableName, table := range tables {
		declared := make(map[string]struct{}, len(table.Module.ChatModel.ToolMCPList))
		for _, entry := range table.Module.ChatModel.ToolMCPList {
			if entry.Local != nil {
				if name := strings.TrimSpace(entry.Local.Name); name != "" {
					declared[name] = struct{}{}
				}
			}
		}
		for _, name := range ordered {
			if _, exists := declared[name]; exists {
				continue
			}
			table.Module.ChatModel.ToolMCPList = append(table.Module.ChatModel.ToolMCPList, model.ToolMCPConfig{
				Local: &model.LocalToolParameters{Name: name},
			})
			declared[name] = struct{}{}
		}
		tables[tableName] = table
	}
}

func canvasStateStoreFor(database *gorm.DB) (drawingapp.StateStore, error) {
	if database == nil {
		return drawingapp.NewInMemoryStateStore(), nil
	}
	store, err := persistence.NewCanvasStateStore(database)
	if err != nil {
		return nil, err
	}
	return store, nil
}

// buildDrawingService wires Eino into the model-to-DiagramSpec capability and
// makes that capability available only through the ReAct drawing action. ADK
// remains responsible for conversational workflows; it is not reused as a
// graph/data-transformation engine.
func buildDrawingService(ctx context.Context, tables map[string]model.AiAgentConfigTable, provider ports.ModelProvider, engine *diagram.Engine, store drawingapp.StateStore) (*drawingapp.Service, *eino.DiagramCapabilityGraph, ports.ChatModel, error) {
	if provider == nil || engine == nil {
		return nil, nil, nil, fmt.Errorf("drawing service dependencies are required")
	}
	table, ok := defaultDrawingTable(tables)
	if !ok {
		return nil, nil, nil, fmt.Errorf("no agent table is available for DiagramSpec generation")
	}
	api, err := provider.NewAPI(ctx, table.Module.AiAPI)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create Eino DiagramSpec model API: %w", err)
	}
	// The Eino graph requires a strict JSON response, not the conversational
	// tool list configured for ADK's free-form agent invocation.
	chatModel, err := provider.NewChatModel(ctx, api, table.Module.ChatModel, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create Eino DiagramSpec chat model: %w", err)
	}
	specGenerator, err := eino.NewChatSpecGenerator(chatModel)
	if err != nil {
		return nil, nil, nil, err
	}
	graph, err := eino.NewDiagramCapabilityGraph(engine, specGenerator)
	if err != nil {
		return nil, nil, nil, err
	}
	reactAgent, err := react.NewAgent(engine, []react.Template{
		{ID: "business-flow", Name: "业务流程图", Keywords: []string{"业务", "流程", "审批"}},
		{ID: "system-architecture", Name: "系统架构图", Keywords: []string{"系统", "架构", "服务"}},
	})
	if err != nil {
		return nil, nil, nil, err
	}
	reactPlanner, err := eino.NewReActPlanner(chatModel)
	if err != nil {
		return nil, nil, nil, err
	}
	reactAgent.WithPlanner(reactPlanner)
	reactAgent.WithGenerator(graph)
	service, err := drawingapp.NewService(reactAgent, store)
	if err != nil {
		return nil, nil, nil, err
	}
	return service, graph, chatModel, nil
}

func buildComplexDrawingService(chatModel ports.ChatModel, graph *eino.DiagramCapabilityGraph, engine *diagram.Engine, store drawingapp.StateStore) (*drawingapp.ComplexService, error) {
	planner, err := orchestrationinfra.NewChatPlanner(chatModel)
	if err != nil {
		return nil, err
	}
	executor, err := orchestrationinfra.NewEinoExecutor(graph)
	if err != nil {
		return nil, err
	}
	// A complex workflow has two quality gates: DiagramReviewer remains the
	// deterministic structural/XML gate, while SemanticDiagramReviewer uses a
	// constrained Eino graph to detect business-flow omissions before a canvas
	// artifact is committed.
	reviewer, err := orchestrationinfra.NewSemanticDiagramReviewer(engine, chatModel)
	if err != nil {
		return nil, err
	}
	orchestrator, err := domainorchestration.New(planner, executor, reviewer, 2)
	if err != nil {
		return nil, err
	}
	return drawingapp.NewComplexService(orchestrator, store)
}

func defaultDrawingTable(tables map[string]model.AiAgentConfigTable) (model.AiAgentConfigTable, bool) {
	if len(tables) == 0 {
		return model.AiAgentConfigTable{}, false
	}
	keys := make([]string, 0, len(tables))
	for key := range tables {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return tables[keys[0]], true
}

func (e *Engine) Run() error {
	addr := e.Application.Server.Addr
	if addr == "" {
		addr = ":8091"
	}
	if e.Logger != nil {
		e.Logger.Info("http server listening", zap.String("addr", addr))
	}
	return e.Router.Run(addr)
}

func newRouter(env string) *gin.Engine {
	if env == "prod" || env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	router.Use(gin.Recovery())
	if env != "prod" && env != "production" {
		router.Use(gin.Logger())
	}
	router.Use(corsMiddleware())
	router.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	return router
}

func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Vary", "Origin")
		} else {
			c.Header("Access-Control-Allow-Origin", "*")
		}
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")
		c.Header("Access-Control-Allow-Credentials", "true")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func loadAgentTables(paths []string) (map[string]model.AiAgentConfigTable, error) {
	merged := make(map[string]model.AiAgentConfigTable)
	for _, raw := range paths {
		path := strings.TrimSpace(raw)
		if path == "" {
			continue
		}
		expanded := os.ExpandEnv(path)
		tables, err := config.LoadAgentTablesFile(expanded)
		if err != nil {
			return nil, err
		}
		for name, table := range tables {
			merged[name] = table
		}
	}
	return merged, nil
}
