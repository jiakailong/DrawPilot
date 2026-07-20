package persistence

import (
	"context"
	"errors"
	"testing"

	"drawpilot/internal/domain/execution"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCanvasStateStorePersistsSnapshotAndRejectsStaleCAS(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	store, err := NewCanvasStateStore(db)
	if err != nil {
		t.Fatalf("NewCanvasStateStore() error = %v", err)
	}
	initial, err := store.Load(context.Background(), "tenant:user:session")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if initial.Version != 0 || initial.CanvasRevision != 0 || len(initial.State) != 0 {
		t.Fatalf("initial snapshot = %#v", initial)
	}

	updated, err := store.Apply(context.Background(), "tenant:user:session", initial.Version, []execution.StatePatch{{
		Namespace: execution.NamespaceCanonical,
		Values: map[string]any{
			"diagram_spec":    map[string]any{"nodes": []any{map[string]any{"id": "start"}}},
			"canvas_revision": uint64(1),
		},
	}})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if updated.Version != 1 || updated.CanvasRevision != 1 {
		t.Fatalf("updated snapshot = %#v", updated)
	}

	secondInstance, err := NewCanvasStateStore(db)
	if err != nil {
		t.Fatalf("NewCanvasStateStore() second instance error = %v", err)
	}
	loaded, err := secondInstance.Load(context.Background(), "tenant:user:session")
	if err != nil {
		t.Fatalf("second Load() error = %v", err)
	}
	if loaded.Version != 1 || loaded.CanvasRevision != 1 || loaded.State["diagram_spec"] == nil {
		t.Fatalf("loaded snapshot = %#v", loaded)
	}
	_, err = secondInstance.Apply(context.Background(), "tenant:user:session", 0, nil)
	if !errors.Is(err, execution.ErrStateVersionConflict) {
		t.Fatalf("stale Apply() error = %v, want ErrStateVersionConflict", err)
	}
}

func TestCanvasStateStoreRejectsBranchPatch(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	store, err := NewCanvasStateStore(db)
	if err != nil {
		t.Fatalf("NewCanvasStateStore() error = %v", err)
	}
	_, err = store.Apply(context.Background(), "tenant:user:session", 0, []execution.StatePatch{{
		Namespace: execution.NamespaceBranch,
		Values:    map[string]any{"candidate": "draft"},
	}})
	if err == nil {
		t.Fatal("Apply() error = nil for branch patch")
	}
}
