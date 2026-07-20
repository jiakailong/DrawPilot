// Package drawing provides the application boundary for stateful canvas
// editing. It commits only validated execution.StatePatch values produced by
// the ReAct agent, keeping the agent itself free of storage concerns.
package drawing

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/execution"
	"drawpilot/internal/infrastructure/diagram"
	"drawpilot/internal/infrastructure/react"
)

// ErrStateVersionConflict is retained at the application boundary for
// compatibility. Storage adapters use the domain error so callers can detect
// optimistic-lock conflicts independently of the selected StateStore.
var ErrStateVersionConflict = execution.ErrStateVersionConflict

type Command struct {
	UserID       string
	SessionID    string
	InvocationID string
	Message      string
	Arguments    map[string]any
	Canvas       *diagram.DiagramSpec
	Knowledge    model.KnowledgeContext
}

type Result struct {
	Intent         react.Intent
	Spec           diagram.DiagramSpec
	XML            string
	Templates      []react.Template
	Trace          []react.TraceStep
	Mutated        bool
	Version        uint64
	CanvasRevision uint64
	Evidence       []model.KnowledgeEvidence
}

// StateStore is the persistence boundary for canonical canvas state. Its CAS
// contract makes the immutable execution.Snapshot meaningful even when a
// durable Redis/MySQL implementation replaces the in-memory default.
type StateStore interface {
	Load(context.Context, string) (execution.Snapshot, error)
	Apply(context.Context, string, uint64, []execution.StatePatch) (execution.Snapshot, error)
}

type Service struct {
	agent   *react.Agent
	store   StateStore
	counter atomic.Uint64
}

func NewService(agent *react.Agent, store StateStore) (*Service, error) {
	if agent == nil {
		return nil, fmt.Errorf("ReAct drawing agent is required")
	}
	if store == nil {
		return nil, fmt.Errorf("canvas state store is required")
	}
	return &Service{agent: agent, store: store}, nil
}

func (s *Service) Run(ctx context.Context, command Command) (Result, error) {
	if s == nil || s.agent == nil || s.store == nil {
		return Result{}, fmt.Errorf("drawing service is required")
	}
	if err := validateCommand(command); err != nil {
		return Result{}, err
	}
	key := stateKey(command.UserID, command.SessionID)
	snapshot, err := s.store.Load(ctx, key)
	if err != nil {
		return Result{}, fmt.Errorf("load canvas session: %w", err)
	}
	invocationID := strings.TrimSpace(command.InvocationID)
	if invocationID == "" {
		invocationID = "react-" + strconv.FormatUint(s.counter.Add(1), 10)
	}
	envelope := execution.NewEnvelope(execution.Identity{
		SessionID: command.SessionID, UserID: command.UserID, InvocationID: invocationID, NodeID: "react-drawing",
	}, snapshot, map[string]any{"message": command.Message})
	reactResult, err := s.agent.Run(ctx, envelope, react.Request{
		Message: commandPrompt(command), Arguments: cloneArguments(command.Arguments), Canvas: cloneCanvas(command.Canvas),
	})
	if err != nil {
		return Result{}, err
	}
	updated, err := s.store.Apply(ctx, key, snapshot.Version, envelope.Patches())
	if err != nil {
		return Result{}, fmt.Errorf("commit canvas state: %w", err)
	}
	return Result{
		Intent: reactResult.Intent, Spec: cloneSpec(reactResult.Spec), XML: reactResult.XML,
		Templates: cloneTemplates(reactResult.Templates), Trace: cloneTrace(reactResult.Trace), Mutated: reactResult.Mutated,
		Version: updated.Version, CanvasRevision: updated.CanvasRevision,
		Evidence: cloneKnowledgeEvidence(command.Knowledge.Evidence),
	}, nil
}

func commandPrompt(command Command) string {
	if context := strings.TrimSpace(command.Knowledge.Context); context != "" {
		return strings.TrimSpace(command.Message) + "\n\n" + context
	}
	return command.Message
}

func cloneKnowledgeEvidence(evidence []model.KnowledgeEvidence) []model.KnowledgeEvidence {
	return append([]model.KnowledgeEvidence(nil), evidence...)
}

func validateCommand(command Command) error {
	if strings.TrimSpace(command.UserID) == "" {
		return fmt.Errorf("drawing user id is required")
	}
	if strings.TrimSpace(command.SessionID) == "" {
		return fmt.Errorf("drawing session id is required")
	}
	if strings.TrimSpace(command.Message) == "" {
		return fmt.Errorf("drawing message is required")
	}
	return nil
}

func stateKey(userID, sessionID string) string {
	return strings.TrimSpace(userID) + ":" + strings.TrimSpace(sessionID)
}

type InMemoryStateStore struct {
	mu      sync.Mutex
	entries map[string]execution.Snapshot
}

func NewInMemoryStateStore() *InMemoryStateStore {
	return &InMemoryStateStore{entries: make(map[string]execution.Snapshot)}
}

func (s *InMemoryStateStore) Load(ctx context.Context, key string) (execution.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return execution.Snapshot{}, err
	}
	if s == nil {
		return execution.Snapshot{}, fmt.Errorf("canvas state store is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot, ok := s.entries[key]
	if !ok {
		snapshot = execution.Snapshot{State: map[string]any{}}
		s.entries[key] = snapshot
	}
	return cloneSnapshot(snapshot), nil
}

func (s *InMemoryStateStore) Apply(ctx context.Context, key string, expectedVersion uint64, patches []execution.StatePatch) (execution.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return execution.Snapshot{}, err
	}
	if s == nil {
		return execution.Snapshot{}, fmt.Errorf("canvas state store is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, ok := s.entries[key]
	if !ok {
		current = execution.Snapshot{State: map[string]any{}}
	}
	if current.Version != expectedVersion {
		return execution.Snapshot{}, fmt.Errorf("%w: expected %d, current %d", ErrStateVersionConflict, expectedVersion, current.Version)
	}
	next := cloneSnapshot(current)
	for _, patch := range patches {
		if patch.Namespace != execution.NamespaceCanonical && patch.Namespace != execution.NamespaceUser {
			return execution.Snapshot{}, fmt.Errorf("cannot commit patch namespace %q", patch.Namespace)
		}
		for field, value := range patch.Values {
			next.State[field] = cloneValue(value)
		}
	}
	if candidate, ok := next.State["canvas_revision"]; ok {
		revision, err := stateUint64(candidate)
		if err != nil {
			return execution.Snapshot{}, fmt.Errorf("canvas_revision: %w", err)
		}
		if revision < current.CanvasRevision {
			return execution.Snapshot{}, fmt.Errorf("canvas_revision cannot move backwards from %d to %d", current.CanvasRevision, revision)
		}
		next.CanvasRevision = revision
	}
	next.Version = current.Version + 1
	s.entries[key] = cloneSnapshot(next)
	return cloneSnapshot(next), nil
}

func stateUint64(value any) (uint64, error) {
	switch typed := value.(type) {
	case uint64:
		return typed, nil
	case uint:
		return uint64(typed), nil
	case int:
		if typed >= 0 {
			return uint64(typed), nil
		}
	case int64:
		if typed >= 0 {
			return uint64(typed), nil
		}
	case float64:
		if typed >= 0 && typed == float64(uint64(typed)) {
			return uint64(typed), nil
		}
	case json.Number:
		parsed, err := strconv.ParseUint(string(typed), 10, 64)
		if err == nil {
			return parsed, nil
		}
	}
	return 0, fmt.Errorf("must be a non-negative integer, got %T", value)
}

func cloneSnapshot(snapshot execution.Snapshot) execution.Snapshot {
	return execution.Snapshot{Version: snapshot.Version, CanvasRevision: snapshot.CanvasRevision, State: cloneState(snapshot.State)}
}

func cloneState(state map[string]any) map[string]any {
	if len(state) == 0 {
		return map[string]any{}
	}
	result := make(map[string]any, len(state))
	for key, value := range state {
		result[key] = cloneValue(value)
	}
	return result
}

func cloneValue(value any) any {
	if value == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var result any
	if err := json.Unmarshal(raw, &result); err != nil {
		return value
	}
	return result
}

func cloneArguments(arguments map[string]any) map[string]any { return cloneState(arguments) }

func cloneCanvas(canvas *diagram.DiagramSpec) *diagram.DiagramSpec {
	if canvas == nil {
		return nil
	}
	result := cloneSpec(*canvas)
	return &result
}

func cloneSpec(spec diagram.DiagramSpec) diagram.DiagramSpec {
	return diagram.DiagramSpec{Name: spec.Name, Nodes: append([]diagram.Node(nil), spec.Nodes...), Edges: append([]diagram.Edge(nil), spec.Edges...)}
}

func cloneTemplates(templates []react.Template) []react.Template {
	result := make([]react.Template, len(templates))
	for index, template := range templates {
		result[index] = react.Template{ID: template.ID, Name: template.Name, Keywords: append([]string(nil), template.Keywords...)}
	}
	return result
}

func cloneTrace(trace []react.TraceStep) []react.TraceStep {
	return append([]react.TraceStep(nil), trace...)
}
