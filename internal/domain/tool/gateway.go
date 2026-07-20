package tool

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

var (
	ErrToolUnavailable  = errors.New("tool is unavailable")
	ErrToolUnauthorized = errors.New("tool call is unauthorized")
	ErrInvalidCall      = errors.New("tool call is invalid")
)

// Gateway applies policy before a capability receives input, and retains only
// successful idempotency receipts. It is intentionally independent of model
// and MCP transports.
type Gateway struct {
	mu          sync.Mutex
	definitions map[string]Definition
	receipts    map[string]Result
	inFlight    map[string]*inFlightCall
}

type inFlightCall struct {
	done   chan struct{}
	result Result
	err    error
}

func NewGateway(definitions []Definition) *Gateway {
	registered := make(map[string]Definition, len(definitions))
	for _, definition := range definitions {
		id := strings.TrimSpace(definition.ID)
		if id == "" {
			continue
		}
		definition.ID = id
		registered[id] = definition
	}
	return &Gateway{
		definitions: registered,
		receipts:    make(map[string]Result),
		inFlight:    make(map[string]*inFlightCall),
	}
}

func (g *Gateway) Call(ctx context.Context, call Call) (Result, error) {
	if g == nil {
		return Result{}, ErrToolUnavailable
	}
	call = copyCall(call)
	definition, err := g.definition(call.ToolID)
	if err != nil {
		return Result{}, err
	}
	if definition.Authorize != nil {
		if err := definition.Authorize(ctx, call); err != nil {
			return Result{}, fmt.Errorf("%w: %s: %v", ErrToolUnauthorized, definition.ID, err)
		}
	}
	if definition.Validate != nil {
		if err := definition.Validate(call); err != nil {
			return Result{}, fmt.Errorf("%w: %s: %v", ErrInvalidCall, definition.ID, err)
		}
	}

	if call.IdempotencyKey == "" {
		return invoke(definition, ctx, call)
	}
	return g.callIdempotently(definition, ctx, call)
}

func (g *Gateway) definition(toolID string) (Definition, error) {
	toolID = strings.TrimSpace(toolID)
	g.mu.Lock()
	definition, found := g.definitions[toolID]
	g.mu.Unlock()
	if !found || definition.Disabled || definition.Invoke == nil {
		return Definition{}, fmt.Errorf("%w: %q", ErrToolUnavailable, toolID)
	}
	return definition, nil
}

func (g *Gateway) callIdempotently(definition Definition, ctx context.Context, call Call) (Result, error) {
	key := definition.ID + ":" + call.IdempotencyKey
	g.mu.Lock()
	if receipt, found := g.receipts[key]; found {
		g.mu.Unlock()
		receipt.FromCache = true
		return copyResult(receipt), nil
	}
	if pending, found := g.inFlight[key]; found {
		g.mu.Unlock()
		select {
		case <-pending.done:
			if pending.err != nil {
				return Result{}, pending.err
			}
			result := copyResult(pending.result)
			result.FromCache = true
			return result, nil
		case <-ctx.Done():
			return Result{}, ctx.Err()
		}
	}
	pending := &inFlightCall{done: make(chan struct{})}
	g.inFlight[key] = pending
	g.mu.Unlock()

	result, err := invoke(definition, ctx, call)
	g.mu.Lock()
	if err == nil {
		result = copyResult(result)
		result.FromCache = false
		g.receipts[key] = result
	}
	pending.result = copyResult(result)
	pending.err = err
	delete(g.inFlight, key)
	close(pending.done)
	g.mu.Unlock()
	return result, err
}

func invoke(definition Definition, ctx context.Context, call Call) (Result, error) {
	result, err := definition.Invoke(ctx, call)
	if err != nil {
		return Result{}, err
	}
	return copyResult(result), nil
}

func copyCall(call Call) Call {
	call.ToolID = strings.TrimSpace(call.ToolID)
	call.IdempotencyKey = strings.TrimSpace(call.IdempotencyKey)
	call.Arguments = copyValues(call.Arguments)
	return call
}

func copyResult(result Result) Result {
	return Result{Output: copyValues(result.Output), FromCache: result.FromCache}
}

func copyValues(values map[string]any) map[string]any {
	if len(values) == 0 {
		return map[string]any{}
	}
	copy := make(map[string]any, len(values))
	for key, value := range values {
		copy[key] = value
	}
	return copy
}
