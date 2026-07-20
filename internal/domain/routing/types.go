// Package routing contains framework-independent decisions made before a
// DrawPilot Run starts. A Binding is immutable for the lifetime of that Run.
package routing

import "errors"

var ErrInvalidWorkflowRef = errors.New("workflow reference is invalid")

type Intent string

const (
	IntentCanvasEdit       Intent = "canvas_edit"
	IntentSimpleGenerate   Intent = "simple_generate"
	IntentComplexGenerate  Intent = "complex_generate"
	IntentResearchGenerate Intent = "research_generate"
	IntentUnknown          Intent = "unknown"
)

// WorkflowRef identifies one allow-listed execution target. Executor is an
// explicit adapter kind such as adk_v2, react, or plan_execute_replan.
type WorkflowRef struct {
	ID       string
	Version  string
	Digest   string
	Executor string
}

type Assessment struct {
	Intent     Intent
	Confidence float64
	Source     string
}

type Binding struct {
	Workflow        WorkflowRef
	Intent          Intent
	SelectionSource string
}

type Candidate struct {
	Intent   Intent
	Workflow WorkflowRef
	Priority int
	Enabled  bool
}

// Selector chooses one allow-listed candidate for an assessment. It is pure:
// callers can persist its returned Binding before invoking an executor.
type Selector interface {
	Select(Assessment, []Candidate, WorkflowRef) (Binding, error)
}
