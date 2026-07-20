package drawing

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/routing"
)

func TestReActExecutorStreamsValidatedXML(t *testing.T) {
	executor, err := NewReActExecutor(
		routing.WorkflowRef{ID: "drawpilot-react", Version: "v1", Executor: "react"},
		fakeReActRunService{result: Result{XML: "<mxfile/>"}},
	)
	if err != nil {
		t.Fatalf("NewReActExecutor() error = %v", err)
	}
	if got := drainChatExecutor(t, executor, "把审批节点改成红色"); got != "<mxfile/>" {
		t.Fatalf("output = %q", got)
	}
}

func TestComplexExecutorRejectsEmptyXML(t *testing.T) {
	executor, err := NewComplexExecutor(
		routing.WorkflowRef{ID: "drawpilot-plan-execute-replan", Version: "v1", Executor: "plan_execute_replan"},
		fakeComplexRunService{},
	)
	if err != nil {
		t.Fatalf("NewComplexExecutor() error = %v", err)
	}
	_, errs := executor.Stream(context.Background(), "user", "session", model.ChatContent{Texts: []model.TextPart{{Message: "复杂审批流程"}}})
	err = <-errs
	if err == nil || !strings.Contains(err.Error(), "draw.io XML") {
		t.Fatalf("Stream() error = %v", err)
	}
}

func drainChatExecutor(t *testing.T, executor interface {
	Stream(context.Context, string, string, model.ChatContent) (<-chan string, <-chan error)
}, message string) string {
	t.Helper()
	outputs, errs := executor.Stream(context.Background(), "user", "session", model.ChatContent{Texts: []model.TextPart{{Message: message}}})
	for outputs != nil || errs != nil {
		select {
		case output, ok := <-outputs:
			if !ok {
				outputs = nil
				continue
			}
			return output
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Fatal("executor returned no output")
	return ""
}

type fakeReActRunService struct {
	result Result
	err    error
}

func (s fakeReActRunService) Run(context.Context, Command) (Result, error) { return s.result, s.err }

type fakeComplexRunService struct {
	result ComplexResult
	err    error
}

func (s fakeComplexRunService) Run(context.Context, Command) (ComplexResult, error) {
	return s.result, s.err
}
