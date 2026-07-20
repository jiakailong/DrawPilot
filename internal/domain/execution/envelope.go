// Package execution contains the invocation-scoped context passed through a
// workflow node's responsibility chain. It is intentionally separate from
// armory.DynamicContext, which is only a process-startup assembly context.
package execution

import (
	"fmt"
	"strings"
	"sync"
)

// PatchNamespace determines where a proposed state change may be applied by a
// later persistence boundary.
type PatchNamespace string

const (
	NamespaceCanonical PatchNamespace = "canonical"
	NamespaceBranch    PatchNamespace = "branch"
	NamespaceUser      PatchNamespace = "user"
)

// Identity identifies one node invocation without holding any mutable session
// state. BranchPath is empty for a canonical path and non-empty for parallel
// branch work.
type Identity struct {
	SessionID      string
	InvocationID   string
	RunID          string
	NodeID         string
	UserID         string
	TenantID       string
	BranchPath     string
	IdempotencyKey string
}

// Snapshot is a read-only view of durable session state for the invocation.
// NewEnvelope copies it so later mutations by a repository caller cannot leak
// into a node that is already running.
type Snapshot struct {
	Version        uint64
	CanvasRevision uint64
	State          map[string]any
}

// StatePatch is a proposal only. StatePatchHandler validates it, and a future
// SessionService adapter is the sole component that can persist it.
type StatePatch struct {
	Namespace PatchNamespace
	Values    map[string]any
}

// Envelope keeps all invocation data private behind copy-on-read methods.
// Patches are appended in node order and never write a database directly.
type Envelope struct {
	mu       sync.RWMutex
	identity Identity
	snapshot Snapshot
	input    map[string]any
	patches  []StatePatch
}

func NewEnvelope(identity Identity, snapshot Snapshot, input map[string]any) *Envelope {
	return &Envelope{
		identity: identity,
		snapshot: Snapshot{
			Version:        snapshot.Version,
			CanvasRevision: snapshot.CanvasRevision,
			State:          copyValues(snapshot.State),
		},
		input: copyValues(input),
	}
}

func (e *Envelope) Identity() Identity {
	if e == nil {
		return Identity{}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.identity
}

func (e *Envelope) StateValue(key string) (any, bool) {
	if e == nil {
		return nil, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	value, ok := e.snapshot.State[key]
	return copyValue(value), ok
}

// CanvasRevision returns the optimistic-lock version captured with the
// immutable session snapshot. Runtime adapters use it only to propose the
// next revision; the persistence boundary remains responsible for enforcing
// the compare-and-set write.
func (e *Envelope) CanvasRevision() uint64 {
	if e == nil {
		return 0
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.snapshot.CanvasRevision
}

func (e *Envelope) InputValue(key string) (any, bool) {
	if e == nil {
		return nil, false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	value, ok := e.input[key]
	return copyValue(value), ok
}

func (e *Envelope) Propose(patch StatePatch) error {
	if e == nil {
		return fmt.Errorf("%w: envelope is required", ErrInvalidPatch)
	}
	if patch.Namespace == "" {
		return fmt.Errorf("%w: namespace is required", ErrInvalidPatch)
	}
	if len(patch.Values) == 0 {
		return fmt.Errorf("%w: values are required", ErrInvalidPatch)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.patches = append(e.patches, StatePatch{
		Namespace: patch.Namespace,
		Values:    copyValues(patch.Values),
	})
	return nil
}

func (e *Envelope) Patches() []StatePatch {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	patches := make([]StatePatch, len(e.patches))
	for index, patch := range e.patches {
		patches[index] = StatePatch{Namespace: patch.Namespace, Values: copyValues(patch.Values)}
	}
	return patches
}

func copyValues(values map[string]any) map[string]any {
	if len(values) == 0 {
		return map[string]any{}
	}
	result := make(map[string]any, len(values))
	for key, value := range values {
		result[key] = copyValue(value)
	}
	return result
}

func copyValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return copyValues(typed)
	case []any:
		result := make([]any, len(typed))
		for index, item := range typed {
			result[index] = copyValue(item)
		}
		return result
	case map[string]string:
		result := make(map[string]string, len(typed))
		for key, item := range typed {
			result[key] = item
		}
		return result
	case []string:
		return append([]string(nil), typed...)
	default:
		return value
	}
}

func isCanonicalBranch(identity Identity) bool {
	return strings.TrimSpace(identity.BranchPath) == ""
}
