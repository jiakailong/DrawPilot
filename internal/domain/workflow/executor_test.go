package workflow

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestSequentialExecutesChildrenInOrder(t *testing.T) {
	var got []string
	root := Sequential(
		"root",
		Leaf("one", func(_ context.Context, _ *Execution) error {
			got = append(got, "one")
			return nil
		}),
		Leaf("two", func(_ context.Context, _ *Execution) error {
			got = append(got, "two")
			return nil
		}),
	)

	if err := root.Execute(context.Background(), NewExecution()); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if want := []string{"one", "two"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("execution order = %#v, want %#v", got, want)
	}
}

func TestParallelUsesIsolatedBranches(t *testing.T) {
	root := Parallel(
		"drafts",
		Leaf("a", func(_ context.Context, execution *Execution) error {
			execution.Set("candidate", "a")
			return nil
		}),
		Leaf("b", func(_ context.Context, execution *Execution) error {
			execution.Set("candidate", "b")
			return nil
		}),
	)

	execution := NewExecution()
	if err := root.Execute(context.Background(), execution); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, ok := execution.Value("candidate"); ok {
		t.Fatal("parallel branch value leaked into canonical execution")
	}
	if got := execution.BranchValues("drafts/a")["candidate"]; got != "a" {
		t.Fatalf("branch a candidate = %v, want a", got)
	}
	if got := execution.BranchValues("drafts/b")["candidate"]; got != "b" {
		t.Fatalf("branch b candidate = %v, want b", got)
	}
}

func TestLoopStopsWhenBodyMakesNoProgress(t *testing.T) {
	root := Loop(
		"repair",
		3,
		AlwaysContinue,
		Leaf("same", func(_ context.Context, _ *Execution) error { return nil }),
	)

	err := root.Execute(context.Background(), NewExecution())
	if !errors.Is(err, ErrLoopNoProgress) {
		t.Fatalf("Execute() error = %v, want ErrLoopNoProgress", err)
	}
}

func TestLoopStopsAtIterationLimit(t *testing.T) {
	root := Loop(
		"repair",
		2,
		AlwaysContinue,
		Leaf("improve", func(_ context.Context, execution *Execution) error {
			execution.Set("iteration", execution.Revision()+1)
			return nil
		}),
	)

	err := root.Execute(context.Background(), NewExecution())
	if !errors.Is(err, ErrLoopLimit) {
		t.Fatalf("Execute() error = %v, want ErrLoopLimit", err)
	}
}

func TestLoopStopsWhenPredicateSignalsCompletion(t *testing.T) {
	root := Loop(
		"repair",
		5,
		func(_ *Execution, iteration int) bool { return iteration < 1 },
		Leaf("improve", func(_ context.Context, execution *Execution) error {
			execution.Set("iteration", execution.Revision()+1)
			return nil
		}),
	)

	if err := root.Execute(context.Background(), NewExecution()); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestRegistryKeepsPublishedSnapshotImmutable(t *testing.T) {
	registry := NewRegistry()
	snapshot, err := registry.Publish(Definition{
		ID:      "draw",
		Version: "v1",
		Root:    Sequential("root"),
	})
	if err != nil {
		t.Fatalf("Publish() error = %v", err)
	}

	snapshot.Definition.ID = "mutated"
	resolved, ok := registry.Resolve("draw", "v1")
	if !ok {
		t.Fatal("Resolve() returned false")
	}
	if resolved.Definition.ID != "draw" {
		t.Fatalf("resolved definition ID = %q, want draw", resolved.Definition.ID)
	}
}
