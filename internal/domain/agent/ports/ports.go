package ports

import (
	"context"
	"strings"
	"sync"
	"time"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/routing"
	"drawpilot/internal/domain/workflow"
)

type ModelProvider interface {
	NewAPI(ctx context.Context, config model.AiAPIConfig) (ModelAPI, error)
	NewChatModel(ctx context.Context, api ModelAPI, config model.ChatModelConfig, tools []Tool) (ChatModel, error)
}

type ModelAPI interface{}

type ChatRole string

const (
	ChatRoleSystem    ChatRole = "system"
	ChatRoleUser      ChatRole = "user"
	ChatRoleAssistant ChatRole = "assistant"
	ChatRoleTool      ChatRole = "tool"
)

type ChatMessage struct {
	Role       ChatRole
	Content    string
	ToolCallID string
	Name       string
	ToolCalls  []ChatToolCall
}

type ChatToolCall struct {
	ID        string
	Name      string
	Arguments string
}

type ChatReply struct {
	Content   string
	ToolCalls []ChatToolCall
}

type ChatStreamEvent struct {
	Delta     string
	ToolCalls []ChatToolCall
	Done      bool
}

type ChatModel interface {
	Generate(ctx context.Context, messages []ChatMessage) (ChatReply, error)
	Stream(ctx context.Context, messages []ChatMessage) (<-chan ChatStreamEvent, <-chan error)
	Tools() []Tool
}

type Tool interface {
	Name() string
}

type ToolDescriptor interface {
	Description() string
}

type MCPToolFactory interface {
	BuildTools(ctx context.Context, config model.ToolMCPConfig) ([]Tool, error)
}

type SkillFactory interface {
	BuildTools(ctx context.Context, config model.ToolSkillsConfig) ([]Tool, error)
}

type ToolRouter interface {
	CallTool(ctx context.Context, name, arguments string) (string, error)
}

type AgentFactory interface {
	NewLLMAgent(ctx context.Context, config model.AgentConfig, chatModel ChatModel) (Agent, error)
	NewLoopAgent(ctx context.Context, config model.AgentWorkflowConfig, subAgents []Agent) (Agent, error)
	NewParallelAgent(ctx context.Context, config model.AgentWorkflowConfig, subAgents []Agent) (Agent, error)
	NewSequentialAgent(ctx context.Context, config model.AgentWorkflowConfig, subAgents []Agent) (Agent, error)
}

type Agent interface {
	Name() string
}

type RunnerPlugin interface {
	Name() string
	OnUserMessage(ctx context.Context, appName, userID, sessionID string, agent Agent, content model.ChatContent) error
	BeforeAgent(ctx context.Context, appName, userID, sessionID string, agent Agent) error
}

type RunnerFactory interface {
	NewRunner(ctx context.Context, appName string, agent Agent, pluginNames []string) (model.Runner, error)
}

// WorkflowRuntimeFactory compiles a published DrawPilot definition and
// returns an executable runner. It is separate from RunnerFactory so legacy
// runtimes can keep supporting the default single-runner path.
type WorkflowRuntimeFactory interface {
	CompileRunner(ctx context.Context, appName string, definition workflow.Definition, agents map[string]Agent, pluginNames []string) (model.Runner, error)
}

// ChatExecutor is one allow-listed execution target selected before a Run.
// It keeps the existing SSE string contract while hiding whether the work is
// performed by ADK, ReAct, or Plan-Execute-Replan.
type ChatExecutor interface {
	Binding() routing.WorkflowRef
	Stream(context.Context, string, string, model.ChatContent) (<-chan string, <-chan error)
}

type ExecutorCatalog interface {
	Resolve(routing.WorkflowRef) (ChatExecutor, bool)
}

type StaticExecutorCatalog struct {
	mu        sync.RWMutex
	executors map[string]ChatExecutor
}

func NewStaticExecutorCatalog(executors ...ChatExecutor) *StaticExecutorCatalog {
	catalog := &StaticExecutorCatalog{executors: make(map[string]ChatExecutor, len(executors))}
	for _, executor := range executors {
		catalog.Register(executor)
	}
	return catalog
}

func (c *StaticExecutorCatalog) Register(executor ChatExecutor) {
	if c == nil || executor == nil {
		return
	}
	ref := executor.Binding()
	if strings.TrimSpace(ref.ID) == "" || strings.TrimSpace(ref.Version) == "" || strings.TrimSpace(ref.Executor) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.executors == nil {
		c.executors = make(map[string]ChatExecutor)
	}
	c.executors[workflowExecutorKey(ref)] = executor
}

func (c *StaticExecutorCatalog) Resolve(ref routing.WorkflowRef) (ChatExecutor, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	executor, ok := c.executors[workflowExecutorKey(ref)]
	c.mu.RUnlock()
	return executor, ok
}

func workflowExecutorKey(ref routing.WorkflowRef) string {
	return strings.TrimSpace(ref.ID) + "\x00" + strings.TrimSpace(ref.Version) + "\x00" + strings.TrimSpace(ref.Executor)
}

// WorkflowCompiler is implemented by runtimes that can compile DrawPilot's
// framework-neutral, versioned rule tree into their native execution graph.
// It intentionally consumes only domain ports, never infrastructure types.
type WorkflowCompiler interface {
	CompileWorkflow(context.Context, workflow.Definition, map[string]Agent) (Agent, error)
}

type AgentRegistry interface {
	Register(agent model.RegisteredAgent) error
	Get(agentID string) (model.RegisteredAgent, bool)
	List() []model.RegisteredAgent
}

type SessionStore interface {
	Get(userID, agentID string) (string, bool)
	Set(userID, agentID, sessionID string) error
}

// RunInvocation identifies one chat/agent execution. Implementations persist
// it in MySQL and may mirror its ordered events to Redis Streams for SSE
// reconnects. The chat service deliberately depends only on this port.
type RunInvocation struct {
	RunID           string
	AppName         string
	AgentID         string
	UserID          string
	SessionID       string
	WorkflowID      string
	WorkflowVersion string
	WorkflowDigest  string
	Intent          string
	SelectionSource string
}

type RunRecorder interface {
	Start(context.Context, RunInvocation) (RunInvocation, error)
	Append(context.Context, RunInvocation, string, string) error
	Finish(context.Context, RunInvocation, error) error
}

type RunEvent struct {
	ID        uint64
	RunID     string
	Type      string
	Payload   string
	CreatedAt time.Time
}

// RunEventReader supports SSE resume using the event ID supplied through the
// standard Last-Event-ID header.
type RunEventReader interface {
	Replay(context.Context, string, uint64, int) ([]RunEvent, error)
}

type InMemoryAgentRegistry struct {
	mu     sync.RWMutex
	agents map[string]model.RegisteredAgent
}

func NewInMemoryAgentRegistry() *InMemoryAgentRegistry {
	return &InMemoryAgentRegistry{agents: make(map[string]model.RegisteredAgent)}
}

func (r *InMemoryAgentRegistry) Register(agent model.RegisteredAgent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.agents[agent.AgentID] = agent
	return nil
}

func (r *InMemoryAgentRegistry) Get(agentID string) (model.RegisteredAgent, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	agent, ok := r.agents[agentID]
	return agent, ok
}

func (r *InMemoryAgentRegistry) List() []model.RegisteredAgent {
	r.mu.RLock()
	defer r.mu.RUnlock()
	agents := make([]model.RegisteredAgent, 0, len(r.agents))
	for _, agent := range r.agents {
		agents = append(agents, agent)
	}
	return agents
}

type InMemorySessionStore struct {
	mu       sync.RWMutex
	sessions map[string]string
}

func NewInMemorySessionStore() *InMemorySessionStore {
	return &InMemorySessionStore{sessions: make(map[string]string)}
}

func (s *InMemorySessionStore) Get(userID, agentID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sessionID, ok := s.sessions[sessionKey(userID, agentID)]
	return sessionID, ok
}

func (s *InMemorySessionStore) Set(userID, agentID, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[sessionKey(userID, agentID)] = sessionID
	return nil
}

func sessionKey(userID, agentID string) string {
	return userID + ":" + agentID
}
