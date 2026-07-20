package dto

import (
	domainorchestration "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/infrastructure/diagram"
)

// DrawingReactRequest drives one stateful ReAct canvas turn. Arguments are
// structured inputs for controlled edit actions (nodes, edges or styles); the
// server never accepts raw draw.io XML as a mutation command.
type DrawingReactRequest struct {
	SessionID        string               `json:"sessionId"`
	InvocationID     string               `json:"invocationId"`
	Message          string               `json:"message"`
	KnowledgeBaseIDs []string             `json:"knowledgeBaseIds"`
	Arguments        map[string]any       `json:"arguments"`
	Canvas           *diagram.DiagramSpec `json:"canvas"`
}

type DrawingTraceResponse struct {
	Thought     string `json:"thought"`
	Action      string `json:"action"`
	Observation string `json:"observation"`
}

type DrawingTemplateResponse struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Keywords []string `json:"keywords"`
}

type DrawingReactResponse struct {
	Intent         string                      `json:"intent"`
	Spec           diagram.DiagramSpec         `json:"spec"`
	XML            string                      `json:"xml"`
	Templates      []DrawingTemplateResponse   `json:"templates"`
	Trace          []DrawingTraceResponse      `json:"trace"`
	Mutated        bool                        `json:"mutated"`
	Version        uint64                      `json:"version"`
	CanvasRevision uint64                      `json:"canvasRevision"`
	Evidence       []KnowledgeEvidenceResponse `json:"evidence"`
}

type DrawingPlanResponse struct {
	Plan           domainorchestration.Plan          `json:"plan"`
	Quality        domainorchestration.QualityReport `json:"quality"`
	Attempts       int                               `json:"attempts"`
	Trace          []domainorchestration.TraceEvent  `json:"trace"`
	Spec           diagram.DiagramSpec               `json:"spec"`
	XML            string                            `json:"xml"`
	Version        uint64                            `json:"version"`
	CanvasRevision uint64                            `json:"canvasRevision"`
	Evidence       []KnowledgeEvidenceResponse       `json:"evidence"`
}
