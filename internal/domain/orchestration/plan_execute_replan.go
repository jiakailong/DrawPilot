// Package orchestration implements the bounded Plan-Execute-Replan control
// loop used for complex business-process diagrams.
package orchestration

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var ErrReplanExhausted = errors.New("quality gate did not accept the plan within the replan budget")

type Stage string

const (
	StageAnalyze Stage = "analyze"
	StageExecute Stage = "execute"
	StageReview  Stage = "review"
	StageReplan  Stage = "replan"
)

type Request struct {
	Task    string
	Context map[string]any
}

// Plan is a structured, versioned plan. Payload can contain a DiagramSpec or
// other typed capability input, but the orchestrator does not write it to a
// session itself.
type Plan struct {
	Version uint
	Goal    string
	Steps   []string
	Payload map[string]any
}

type ExecutionResult struct {
	Artifact map[string]any
}

type QualityReport struct {
	Accepted bool
	Feedback string
	Findings []string
}

type Planner interface {
	Analyze(context.Context, Request) (Plan, error)
	Replan(context.Context, Plan, QualityReport) (Plan, error)
}

type Executor interface {
	Execute(context.Context, Plan) (ExecutionResult, error)
}

type Reviewer interface {
	Review(context.Context, Plan, ExecutionResult) (QualityReport, error)
}

type TraceEvent struct {
	Stage       Stage
	Attempt     int
	PlanVersion uint
	Detail      string
}

type Result struct {
	Plan      Plan
	Execution ExecutionResult
	Quality   QualityReport
	Attempts  int
	Trace     []TraceEvent
}

type Orchestrator struct {
	planner    Planner
	executor   Executor
	reviewer   Reviewer
	maxReplans int
}

func New(planner Planner, executor Executor, reviewer Reviewer, maxReplans int) (*Orchestrator, error) {
	if planner == nil || executor == nil || reviewer == nil {
		return nil, fmt.Errorf("planner, executor and reviewer are required")
	}
	if maxReplans < 0 {
		return nil, fmt.Errorf("max replans cannot be negative")
	}
	return &Orchestrator{planner: planner, executor: executor, reviewer: reviewer, maxReplans: maxReplans}, nil
}

// Run coordinates requirement analysis, drawing execution, quality review and
// feedback-driven replanning. Every attempt is bounded so malformed feedback
// can never create an unbounded agent loop.
func (o *Orchestrator) Run(ctx context.Context, request Request) (Result, error) {
	if o == nil || o.planner == nil || o.executor == nil || o.reviewer == nil {
		return Result{}, fmt.Errorf("Plan-Execute-Replan orchestrator is required")
	}
	if strings.TrimSpace(request.Task) == "" {
		return Result{}, fmt.Errorf("orchestration task is required")
	}
	plan, err := o.planner.Analyze(ctx, cloneRequest(request))
	if err != nil {
		return Result{}, fmt.Errorf("analyze task: %w", err)
	}
	result := Result{Plan: clonePlan(plan), Trace: []TraceEvent{{Stage: StageAnalyze, PlanVersion: plan.Version, Detail: plan.Goal}}}

	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		execution, err := o.executor.Execute(ctx, clonePlan(plan))
		if err != nil {
			return result, fmt.Errorf("execute plan version %d: %w", plan.Version, err)
		}
		result.Execution = cloneExecution(execution)
		result.Attempts = attempt
		result.Trace = append(result.Trace, TraceEvent{Stage: StageExecute, Attempt: attempt, PlanVersion: plan.Version})

		quality, err := o.reviewer.Review(ctx, clonePlan(plan), cloneExecution(execution))
		if err != nil {
			return result, fmt.Errorf("review plan version %d: %w", plan.Version, err)
		}
		result.Quality = cloneQuality(quality)
		result.Trace = append(result.Trace, TraceEvent{Stage: StageReview, Attempt: attempt, PlanVersion: plan.Version, Detail: quality.Feedback})
		if quality.Accepted {
			result.Plan = clonePlan(plan)
			return result, nil
		}

		replans := attempt - 1
		if replans >= o.maxReplans {
			return result, fmt.Errorf("after %d attempts: %w", attempt, ErrReplanExhausted)
		}
		updated, err := o.planner.Replan(ctx, clonePlan(plan), cloneQuality(quality))
		if err != nil {
			return result, fmt.Errorf("replan after attempt %d: %w", attempt, err)
		}
		if updated.Version <= plan.Version {
			return result, fmt.Errorf("replan must advance plan version from %d, got %d", plan.Version, updated.Version)
		}
		plan = updated
		result.Plan = clonePlan(plan)
		result.Trace = append(result.Trace, TraceEvent{Stage: StageReplan, Attempt: attempt, PlanVersion: plan.Version, Detail: quality.Feedback})
	}
}

func cloneRequest(request Request) Request {
	return Request{Task: request.Task, Context: cloneMap(request.Context)}
}

func clonePlan(plan Plan) Plan {
	return Plan{Version: plan.Version, Goal: plan.Goal, Steps: append([]string(nil), plan.Steps...), Payload: cloneMap(plan.Payload)}
}

func cloneExecution(result ExecutionResult) ExecutionResult {
	return ExecutionResult{Artifact: cloneMap(result.Artifact)}
}

func cloneQuality(report QualityReport) QualityReport {
	return QualityReport{Accepted: report.Accepted, Feedback: report.Feedback, Findings: append([]string(nil), report.Findings...)}
}

func cloneMap(source map[string]any) map[string]any {
	if len(source) == 0 {
		return map[string]any{}
	}
	result := make(map[string]any, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}
