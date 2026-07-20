package chat

import (
	"context"
	"testing"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/routing"
)

func TestRunnerExecutorForwardsStreamAndBinding(t *testing.T) {
	ref := routing.WorkflowRef{ID: "drawpilot-chat", Version: "v1", Digest: "digest", Executor: "adk_v2"}
	executor := NewRunnerExecutor(ref, dynamicOutputRunner{output: "<mxfile/>"})
	if got := executor.Binding(); got != ref {
		t.Fatalf("Binding() = %#v, want %#v", got, ref)
	}
	outputs, errs := executor.Stream(context.Background(), "user", "session", model.ChatContent{Texts: []model.TextPart{{Message: "draw"}}})
	if output := <-outputs; output != "<mxfile/>" {
		t.Fatalf("output = %q", output)
	}
	if _, ok := <-errs; ok {
		t.Fatal("unexpected runner executor error")
	}
}

func TestRunnerExecutorReportsMissingRunner(t *testing.T) {
	outputs, errs := NewRunnerExecutor(routing.WorkflowRef{ID: "chat", Version: "v1", Executor: "adk_v2"}, nil).Stream(context.Background(), "user", "session", model.ChatContent{})
	if _, ok := <-outputs; ok {
		t.Fatal("unexpected output")
	}
	if err := <-errs; err != errRunnerExecutorRequired {
		t.Fatalf("error = %v", err)
	}
}
