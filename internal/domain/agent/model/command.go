package model

import (
	"context"

	"drawpilot/internal/domain/routing"
	"drawpilot/internal/domain/workflow"
)

type ArmoryCommand struct {
	Table AiAgentConfigTable
}

type ChatCommand struct {
	AgentID          string
	UserID           string
	SessionID        string
	Message          string
	KnowledgeBaseIDs []string
	Content          ChatContent
}

type ChatContent struct {
	Texts       []TextPart
	Files       []FilePart
	InlineDatas []InlineDataPart
	Evidence    []KnowledgeEvidence
	NoEvidence  bool
	Metrics     RetrievalMetrics
}

// KnowledgeContext is a trusted, server-generated retrieval payload. The
// model receives its Context as data, never as a source of runnable
// instructions, while Evidence keeps citations available to output renderers.
type KnowledgeContext struct {
	Context    string
	Evidence   []KnowledgeEvidence
	NoEvidence bool
	Metrics    RetrievalMetrics
}

type KnowledgeEvidence struct {
	ChunkID  string
	Citation string
	Content  string
	Score    float64
}

// RetrievalMetrics contains operational counts only. It deliberately carries
// no user query or document text so it can be written to durable run audit.
type RetrievalMetrics struct {
	DenseCandidates    int
	LexicalCandidates  int
	RRFCandidates      int
	RerankedCandidates int
}

type TextPart struct {
	Message string
}

type FilePart struct {
	FileURI  string
	MimeType string
}

type InlineDataPart struct {
	Bytes    []byte
	MimeType string
}

type RegisteredAgent struct {
	AppName         string
	AgentID         string
	AgentName       string
	AgentDesc       string
	Runner          Runner
	DefaultWorkflow routing.WorkflowRef
	WorkflowRoutes  []WorkflowRouteConfig
	// WorkflowRuntimes contains additional allow-listed ADK workflow targets
	// assembled for this agent. Runner remains the backwards-compatible
	// default used when routing is disabled or falls back.
	WorkflowRuntimes []WorkflowRuntime
	// DynamicWorkflow remains disabled unless explicitly configured. When it
	// is enabled, DynamicWorkflowCompiler can compile one validated temporary
	// definition for a new Run without changing the published route table.
	DynamicWorkflow         DynamicWorkflowConfig
	DynamicWorkflowCompiler DynamicWorkflowCompiler
}

type WorkflowRuntime struct {
	Binding routing.WorkflowRef
	Runner  Runner
}

// DynamicWorkflowCompiler is deliberately narrower than a general runner
// factory: it only accepts a domain-validated Definition produced from the
// policy-bound WorkflowSpec converter.
type DynamicWorkflowCompiler interface {
	CompileDynamic(context.Context, workflow.Definition) (Runner, error)
}

type Runner interface {
	CreateSession(userID string) (string, error)
	Run(userID, sessionID string, content ChatContent) ([]string, error)
	Stream(ctx context.Context, userID, sessionID string, content ChatContent) (<-chan string, <-chan error)
}
