package chat

import (
	"context"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/routing"
)

// RunnerExecutor adapts an existing model.Runner into the common routing
// executor contract without changing the HTTP SSE payload format.
type RunnerExecutor struct {
	ref    routing.WorkflowRef
	runner model.Runner
}

func NewRunnerExecutor(ref routing.WorkflowRef, runner model.Runner) RunnerExecutor {
	return RunnerExecutor{ref: ref, runner: runner}
}

func (e RunnerExecutor) Binding() routing.WorkflowRef { return e.ref }

func (e RunnerExecutor) Stream(ctx context.Context, userID, sessionID string, content model.ChatContent) (<-chan string, <-chan error) {
	if e.runner == nil {
		outputs := make(chan string)
		errs := make(chan error, 1)
		close(outputs)
		errs <- errRunnerExecutorRequired
		close(errs)
		return outputs, errs
	}
	return e.runner.Stream(ctx, userID, sessionID, content)
}
