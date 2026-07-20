package tool

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestGatewayRejectsUnavailableToolBeforeInvocation(t *testing.T) {
	_, err := NewGateway(nil).Call(context.Background(), Call{ToolID: "baidu.search"})
	if !errors.Is(err, ErrToolUnavailable) {
		t.Fatalf("Call() error = %v, want ErrToolUnavailable", err)
	}
}

func TestGatewayCachesSuccessfulIdempotentCall(t *testing.T) {
	var calls atomic.Int32
	gateway := NewGateway([]Definition{{
		ID: "prompt.optimize",
		Invoke: func(_ context.Context, call Call) (Result, error) {
			calls.Add(1)
			return Result{Output: map[string]any{"prompt": call.Arguments["prompt"]}}, nil
		},
	}})

	first, err := gateway.Call(context.Background(), Call{
		ToolID:         "prompt.optimize",
		IdempotencyKey: "operation-1",
		Arguments:      map[string]any{"prompt": "draw a service"},
	})
	if err != nil {
		t.Fatalf("first Call() error = %v", err)
	}
	second, err := gateway.Call(context.Background(), Call{
		ToolID:         "prompt.optimize",
		IdempotencyKey: "operation-1",
		Arguments:      map[string]any{"prompt": "different input is ignored by receipt"},
	})
	if err != nil {
		t.Fatalf("second Call() error = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("invoke count = %d, want 1", calls.Load())
	}
	if !second.FromCache || second.Output["prompt"] != first.Output["prompt"] {
		t.Fatalf("cached result = %#v, first = %#v", second, first)
	}
}
