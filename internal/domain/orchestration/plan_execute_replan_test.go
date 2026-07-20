package orchestration

import (
	"context"
	"errors"
	"testing"
)

func TestOrchestratorReplansAfterQualityGateRejectsDraft(t *testing.T) {
	planner := &fakePlanner{}
	executor := &fakeExecutor{}
	reviewer := &fakeReviewer{reports: []QualityReport{{Accepted: false, Feedback: "连线缺少审批分支"}, {Accepted: true}}}
	orchestrator, err := New(planner, executor, reviewer, 2)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	result, err := orchestrator.Run(context.Background(), Request{Task: "绘制订单审批流程"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Attempts != 2 || result.Plan.Version != 2 {
		t.Fatalf("result = %#v, want two attempts and replanned version 2", result)
	}
	if planner.replans != 1 || executor.calls != 2 || reviewer.calls != 2 {
		t.Fatalf("calls planner=%d executor=%d reviewer=%d, want 1/2/2", planner.replans, executor.calls, reviewer.calls)
	}
	if len(result.Trace) != 6 || result.Trace[0].Stage != StageAnalyze || result.Trace[3].Stage != StageReplan {
		t.Fatalf("trace = %#v, want analyze/execute/review/replan/execute/review", result.Trace)
	}
}

func TestOrchestratorFailsWhenQualityNeverPasses(t *testing.T) {
	orchestrator, err := New(&fakePlanner{}, &fakeExecutor{}, &fakeReviewer{reports: []QualityReport{{Accepted: false, Feedback: "invalid"}, {Accepted: false, Feedback: "still invalid"}}}, 1)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	_, err = orchestrator.Run(context.Background(), Request{Task: "绘图"})
	if !errors.Is(err, ErrReplanExhausted) {
		t.Fatalf("Run() error = %v, want ErrReplanExhausted", err)
	}
}

type fakePlanner struct{ replans int }

func (p *fakePlanner) Analyze(_ context.Context, request Request) (Plan, error) {
	return Plan{Version: 1, Goal: request.Task, Steps: []string{"analysis", "draw", "review"}}, nil
}

func (p *fakePlanner) Replan(_ context.Context, previous Plan, _ QualityReport) (Plan, error) {
	p.replans++
	previous.Version++
	previous.Steps = append(previous.Steps, "repair")
	return previous, nil
}

type fakeExecutor struct{ calls int }

func (e *fakeExecutor) Execute(_ context.Context, plan Plan) (ExecutionResult, error) {
	e.calls++
	return ExecutionResult{Artifact: map[string]any{"version": plan.Version}}, nil
}

type fakeReviewer struct {
	reports []QualityReport
	calls   int
}

func (r *fakeReviewer) Review(context.Context, Plan, ExecutionResult) (QualityReport, error) {
	index := r.calls
	r.calls++
	if index >= len(r.reports) {
		return r.reports[len(r.reports)-1], nil
	}
	return r.reports[index], nil
}
