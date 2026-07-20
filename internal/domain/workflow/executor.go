package workflow

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Execution is the per-invocation state owned by the workflow executor. The
// canonical values are private to sequential and loop nodes. Parallel nodes
// receive a copy and publish their output into a named branch result instead.
type Execution struct {
	mu       sync.RWMutex
	values   map[string]any
	branches map[string]map[string]any
	revision uint64
	branch   string
}

func NewExecution() *Execution {
	return &Execution{
		values:   make(map[string]any),
		branches: make(map[string]map[string]any),
	}
}

func (e *Execution) Set(key string, value any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.values[key] = value
	e.revision++
}

func (e *Execution) Value(key string) (any, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	value, ok := e.values[key]
	return value, ok
}

func (e *Execution) Revision() uint64 {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.revision
}

// BranchValues returns a copy so consumers cannot mutate a completed branch
// result after the executor has stored it.
func (e *Execution) BranchValues(path string) map[string]any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return copyValues(e.branches[path])
}

func (e *Execution) fork(path string) *Execution {
	e.mu.RLock()
	values := copyValues(e.values)
	e.mu.RUnlock()
	return &Execution{
		values:   values,
		branches: make(map[string]map[string]any),
		branch:   path,
	}
}

func (e *Execution) recordBranch(path string, branch *Execution) {
	branch.mu.RLock()
	values := copyValues(branch.values)
	branch.mu.RUnlock()

	e.mu.Lock()
	e.branches[path] = values
	e.mu.Unlock()
}

func (e *Execution) childBranchPath(parallelID, childID string) string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	parts := make([]string, 0, 3)
	if e.branch != "" {
		parts = append(parts, e.branch)
	}
	parts = append(parts, parallelID, childID)
	return strings.Join(parts, "/")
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

func executeParallel(parent context.Context, node parallelNode, execution *Execution) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	var (
		waitGroup sync.WaitGroup
		errOnce   sync.Once
		firstErr  error
	)
	for _, child := range node.children {
		if child == nil {
			return fmt.Errorf("%w: parallel node %q has a nil child", ErrInvalidNode, node.id)
		}
		child := child
		path := execution.childBranchPath(node.id, child.ID())
		branch := execution.fork(path)
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			if err := child.Execute(ctx, branch); err != nil {
				errOnce.Do(func() {
					firstErr = fmt.Errorf("parallel %q child %q: %w", node.id, child.ID(), err)
					cancel()
				})
				return
			}
			execution.recordBranch(path, branch)
		}()
	}
	waitGroup.Wait()
	return firstErr
}
