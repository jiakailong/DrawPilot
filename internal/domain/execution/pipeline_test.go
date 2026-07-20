package execution

import (
	"context"
	"errors"
	"testing"
)

type executorHandler func(context.Context, *Envelope) error

func (h executorHandler) Handle(ctx context.Context, envelope *Envelope, next Next) error {
	if err := h(ctx, envelope); err != nil {
		return err
	}
	return next(ctx, envelope)
}

func TestPipelinePassesReadOnlySnapshotAndCollectsValidatedPatch(t *testing.T) {
	originalState := map[string]any{"canvas_ref": "v3"}
	envelope := NewEnvelope(
		Identity{SessionID: "s", NodeID: "drawer", BranchPath: "drafts/a"},
		Snapshot{Version: 7, State: originalState},
		map[string]any{"request": "draw"},
	)
	originalState["canvas_ref"] = "mutated-outside"

	pipeline := NewPipeline(
		SessionSnapshotHandler{},
		InputContractHandler{Required: []string{"request"}},
		executorHandler(func(_ context.Context, e *Envelope) error {
			return e.Propose(StatePatch{
				Namespace: NamespaceBranch,
				Values:    map[string]any{"candidate_ref": "c1"},
			})
		}),
		StatePatchHandler{},
	)

	if err := pipeline.Run(context.Background(), envelope); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got, ok := envelope.StateValue("canvas_ref"); !ok || got != "v3" {
		t.Fatalf("snapshot value = %v, %v; want v3, true", got, ok)
	}
	patches := envelope.Patches()
	if len(patches) != 1 || patches[0].Values["candidate_ref"] != "c1" {
		t.Fatalf("patches = %#v", patches)
	}
}

func TestPipelineRejectsCanonicalPatchFromParallelBranch(t *testing.T) {
	envelope := NewEnvelope(
		Identity{SessionID: "s", NodeID: "drawer", BranchPath: "parallel/a"},
		Snapshot{},
		nil,
	)
	if err := envelope.Propose(StatePatch{
		Namespace: NamespaceCanonical,
		Values:    map[string]any{"canvas_ref": "v4"},
	}); err != nil {
		t.Fatalf("Propose() error = %v", err)
	}

	err := NewPipeline(StatePatchHandler{}).Run(context.Background(), envelope)
	if !errors.Is(err, ErrCanonicalPatchFromBranch) {
		t.Fatalf("Run() error = %v, want ErrCanonicalPatchFromBranch", err)
	}
}

func TestInputContractRejectsMissingRequiredValue(t *testing.T) {
	envelope := NewEnvelope(Identity{NodeID: "drawer"}, Snapshot{}, nil)
	err := NewPipeline(InputContractHandler{Required: []string{"request"}}).Run(context.Background(), envelope)
	if !errors.Is(err, ErrInputContract) {
		t.Fatalf("Run() error = %v, want ErrInputContract", err)
	}
}
