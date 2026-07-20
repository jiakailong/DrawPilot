package drawing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/execution"
	domain "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/infrastructure/diagram"
)

// ComplexResult exposes the audited Plan-Execute-Replan trace alongside the
// accepted artifact that was committed to the canonical canvas state.
type ComplexResult struct {
	Plan           domain.Plan
	Quality        domain.QualityReport
	Attempts       int
	Trace          []domain.TraceEvent
	Spec           diagram.DiagramSpec
	XML            string
	Version        uint64
	CanvasRevision uint64
	Evidence       []model.KnowledgeEvidence
}

type ComplexService struct {
	orchestrator *domain.Orchestrator
	store        StateStore
	counter      atomic.Uint64
}

func NewComplexService(orchestrator *domain.Orchestrator, store StateStore) (*ComplexService, error) {
	if orchestrator == nil {
		return nil, fmt.Errorf("Plan-Execute-Replan orchestrator is required")
	}
	if store == nil {
		return nil, fmt.Errorf("canvas state store is required")
	}
	return &ComplexService{orchestrator: orchestrator, store: store}, nil
}

// Run executes analysis -> typed Eino drawing -> deterministic quality review
// and commits only an accepted final artifact. A rejected intermediate draft
// remains invocation-local and cannot overwrite the user's canvas.
func (s *ComplexService) Run(ctx context.Context, command Command) (ComplexResult, error) {
	if s == nil || s.orchestrator == nil || s.store == nil {
		return ComplexResult{}, fmt.Errorf("complex drawing service is required")
	}
	if err := validateCommand(command); err != nil {
		return ComplexResult{}, err
	}
	key := stateKey(command.UserID, command.SessionID)
	snapshot, err := s.store.Load(ctx, key)
	if err != nil {
		return ComplexResult{}, fmt.Errorf("load canvas session: %w", err)
	}
	orchestrationContext := cloneState(snapshot.State)
	if knowledgeContext := strings.TrimSpace(command.Knowledge.Context); knowledgeContext != "" {
		orchestrationContext["knowledge_context"] = knowledgeContext
	}
	orchestrationResult, err := s.orchestrator.Run(ctx, domain.Request{Task: commandPrompt(command), Context: orchestrationContext})
	if err != nil {
		return ComplexResult{}, err
	}
	spec, err := artifactSpec(orchestrationResult.Execution.Artifact["diagram_spec"])
	if err != nil {
		return ComplexResult{}, fmt.Errorf("accepted execution artifact: %w", err)
	}
	xml, _ := orchestrationResult.Execution.Artifact["drawio_xml"].(string)
	if strings.TrimSpace(xml) == "" {
		return ComplexResult{}, fmt.Errorf("accepted execution artifact has no draw.io XML")
	}
	invocationID := strings.TrimSpace(command.InvocationID)
	if invocationID == "" {
		invocationID = fmt.Sprintf("plan-execute-replan-%d", s.counter.Add(1))
	}
	envelope := execution.NewEnvelope(execution.Identity{
		SessionID: command.SessionID, UserID: command.UserID, InvocationID: invocationID, NodeID: "plan-execute-replan",
	}, snapshot, map[string]any{"message": command.Message})
	patch := execution.StatePatch{Namespace: execution.NamespaceCanonical, Values: map[string]any{
		"diagram_spec":        spec,
		"drawio_xml":          xml,
		"canvas_revision":     snapshot.CanvasRevision + 1,
		"complex_plan":        orchestrationResult.Plan,
		"quality_report":      orchestrationResult.Quality,
		"orchestration_trace": orchestrationResult.Trace,
	}}
	if err := envelope.Propose(patch); err != nil {
		return ComplexResult{}, err
	}
	pipeline := execution.NewPipeline(execution.SessionSnapshotHandler{}, execution.InputContractHandler{Required: []string{"message"}}, execution.StatePatchHandler{})
	if err := pipeline.Run(ctx, envelope); err != nil {
		return ComplexResult{}, err
	}
	updated, err := s.store.Apply(ctx, key, snapshot.Version, envelope.Patches())
	if err != nil {
		return ComplexResult{}, fmt.Errorf("commit accepted canvas artifact: %w", err)
	}
	return ComplexResult{
		Plan: clonePlan(orchestrationResult.Plan), Quality: cloneQuality(orchestrationResult.Quality), Attempts: orchestrationResult.Attempts,
		Trace: append([]domain.TraceEvent(nil), orchestrationResult.Trace...), Spec: cloneSpec(spec), XML: xml,
		Version: updated.Version, CanvasRevision: updated.CanvasRevision,
		Evidence: cloneKnowledgeEvidence(command.Knowledge.Evidence),
	}, nil
}

func artifactSpec(value any) (diagram.DiagramSpec, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return diagram.DiagramSpec{}, err
	}
	var spec diagram.DiagramSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return diagram.DiagramSpec{}, err
	}
	return spec, nil
}

func clonePlan(plan domain.Plan) domain.Plan {
	return domain.Plan{Version: plan.Version, Goal: plan.Goal, Steps: append([]string(nil), plan.Steps...), Payload: cloneState(plan.Payload)}
}

func cloneQuality(quality domain.QualityReport) domain.QualityReport {
	return domain.QualityReport{Accepted: quality.Accepted, Feedback: quality.Feedback, Findings: append([]string(nil), quality.Findings...)}
}
