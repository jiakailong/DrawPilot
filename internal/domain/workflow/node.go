// Package workflow defines framework-independent workflow rules and their
// execution semantics. Framework adapters (for example Google ADK) compile
// these rules, rather than making persisted workflow configuration depend on a
// runtime implementation.
package workflow

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrLoopNoProgress prevents a misconfigured loop from consuming its full
	// budget when the body did not update its local execution state.
	ErrLoopNoProgress = errors.New("workflow loop made no progress")
	// ErrLoopLimit reports that the configured loop budget was exhausted before
	// the continuation predicate allowed the loop to finish.
	ErrLoopLimit   = errors.New("workflow loop iteration limit reached")
	ErrInvalidNode = errors.New("workflow node is invalid")
	// ErrUnboundReference is returned only when a published rule tree is run
	// without its runtime compiler binding an agent, capability, or tool leaf.
	ErrUnboundReference = errors.New("workflow reference is not bound to a runtime action")
)

// Node is a workflow rule. Composite nodes execute child rules; leaf nodes
// delegate the actual domain work to an Action.
type Node interface {
	ID() string
	Execute(context.Context, *Execution) error
}

// Action is the work performed by a leaf node. It receives an execution that
// is either canonical (sequential/loop) or branch-local (parallel).
type Action func(context.Context, *Execution) error

// ContinuePredicate decides whether a loop should start an iteration. The
// iteration argument is zero-based.
type ContinuePredicate func(*Execution, int) bool

// AlwaysContinue is useful for fixed-budget loops whose body is expected to
// update execution state on every iteration.
func AlwaysContinue(_ *Execution, _ int) bool { return true }

// Composition identifies the execution semantics of a composite rule.
type Composition string

const (
	CompositionSequential Composition = "sequential"
	CompositionParallel   Composition = "parallel"
)

// Composite exposes a read-only view of a rule tree to runtime compilers.
// Its children are copied so a compiler cannot mutate a published definition.
type Composite interface {
	Node
	Composition() Composition
	Children() []Node
}

// LoopRule exposes bounded loop metadata to runtime compilers.
type LoopRule interface {
	Node
	Body() Node
	MaxIterations() int
	IsStatic() bool
}

// Leaf constructs a domain-work node.
func Leaf(id string, action Action) Node {
	return leafNode{id: id, action: action}
}

// Sequential executes children in declaration order using one execution.
func Sequential(id string, children ...Node) Node {
	return sequentialNode{id: id, children: append([]Node(nil), children...)}
}

// Parallel executes each child against an isolated branch. Branch output is
// retained on the parent execution and must later be combined by an explicit
// reducer; it never silently becomes canonical state.
func Parallel(id string, children ...Node) Node {
	return parallelNode{id: id, children: append([]Node(nil), children...)}
}

// Loop executes body while continueWhen permits it. Every body execution must
// advance the execution revision; otherwise the loop fails with
// ErrLoopNoProgress instead of retrying indefinitely.
func Loop(id string, maxIterations int, continueWhen ContinuePredicate, body Node) Node {
	return loopNode{id: id, maxIterations: maxIterations, continueWhen: continueWhen, body: body}
}

// FixedLoop is a bounded loop suitable for a static runtime compiler such as
// Google ADK's LoopAgent. Dynamic predicates remain supported by Loop and the
// framework-independent executor, but are intentionally not silently reduced
// to a fixed loop by a runtime adapter.
func FixedLoop(id string, maxIterations int, body Node) Node {
	return loopNode{
		id:            id,
		maxIterations: maxIterations,
		continueWhen:  AlwaysContinue,
		body:          body,
		static:        true,
	}
}

// ReferenceKind identifies the runtime binding required by a leaf that came
// from persisted workflow YAML.
type ReferenceKind string

const (
	ReferenceAgent      ReferenceKind = "agent"
	ReferenceCapability ReferenceKind = "capability"
	ReferenceTool       ReferenceKind = "tool"
)

// ReferenceNode exposes a declarative leaf to an ADK/Eino/Tool compiler while
// keeping configuration independent from those framework types.
type ReferenceNode interface {
	Node
	ReferenceKind() ReferenceKind
	Reference() string
}

func Agent(id, reference string) Node {
	return referenceNode{id: id, kind: ReferenceAgent, reference: reference}
}

func Capability(id, reference string) Node {
	return referenceNode{id: id, kind: ReferenceCapability, reference: reference}
}

func Tool(id, reference string) Node {
	return referenceNode{id: id, kind: ReferenceTool, reference: reference}
}

// Condition runs thenNode when stateKey equals expected; otherwise it runs
// elseNode if provided. It deliberately supports only this structured
// predicate, never arbitrary embedded Go expressions or scripts.
func Condition(id, stateKey, expected string, thenNode, elseNode Node) Node {
	return conditionNode{id: id, stateKey: stateKey, expected: expected, thenNode: thenNode, elseNode: elseNode}
}

type leafNode struct {
	id     string
	action Action
}

type referenceNode struct {
	id        string
	kind      ReferenceKind
	reference string
}

func (n referenceNode) ID() string                   { return n.id }
func (n referenceNode) ReferenceKind() ReferenceKind { return n.kind }
func (n referenceNode) Reference() string            { return n.reference }

func (n referenceNode) Execute(_ context.Context, execution *Execution) error {
	if err := validNode(n.id, execution); err != nil {
		return err
	}
	if strings.TrimSpace(n.reference) == "" {
		return fmt.Errorf("%w: %s node %q reference is required", ErrInvalidNode, n.kind, n.id)
	}
	return fmt.Errorf("%w: %s %q", ErrUnboundReference, n.kind, n.reference)
}

func (n leafNode) ID() string { return n.id }

func (n leafNode) Execute(ctx context.Context, execution *Execution) error {
	if err := validNode(n.id, execution); err != nil {
		return err
	}
	if n.action == nil {
		return fmt.Errorf("%w: leaf %q action is required", ErrInvalidNode, n.id)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return n.action(ctx, execution)
}

type sequentialNode struct {
	id       string
	children []Node
}

func (n sequentialNode) ID() string { return n.id }

func (n sequentialNode) Composition() Composition { return CompositionSequential }

func (n sequentialNode) Children() []Node { return append([]Node(nil), n.children...) }

func (n sequentialNode) Execute(ctx context.Context, execution *Execution) error {
	if err := validNode(n.id, execution); err != nil {
		return err
	}
	for _, child := range n.children {
		if child == nil {
			return fmt.Errorf("%w: sequential node %q has a nil child", ErrInvalidNode, n.id)
		}
		if err := child.Execute(ctx, execution); err != nil {
			return fmt.Errorf("sequential %q child %q: %w", n.id, child.ID(), err)
		}
	}
	return nil
}

type parallelNode struct {
	id       string
	children []Node
}

func (n parallelNode) ID() string { return n.id }

func (n parallelNode) Composition() Composition { return CompositionParallel }

func (n parallelNode) Children() []Node { return append([]Node(nil), n.children...) }

func (n parallelNode) Execute(ctx context.Context, execution *Execution) error {
	if err := validNode(n.id, execution); err != nil {
		return err
	}
	return executeParallel(ctx, n, execution)
}

type loopNode struct {
	id            string
	maxIterations int
	continueWhen  ContinuePredicate
	body          Node
	static        bool
}

func (n loopNode) ID() string { return n.id }

func (n loopNode) Body() Node { return n.body }

func (n loopNode) MaxIterations() int { return n.maxIterations }

func (n loopNode) IsStatic() bool { return n.static }

func (n loopNode) Execute(ctx context.Context, execution *Execution) error {
	if err := validNode(n.id, execution); err != nil {
		return err
	}
	if n.maxIterations <= 0 {
		return fmt.Errorf("%w: loop %q max iterations must be positive", ErrInvalidNode, n.id)
	}
	if n.continueWhen == nil || n.body == nil {
		return fmt.Errorf("%w: loop %q requires a predicate and body", ErrInvalidNode, n.id)
	}

	for iteration := 0; iteration < n.maxIterations; iteration++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !n.continueWhen(execution, iteration) {
			return nil
		}
		before := execution.Revision()
		if err := n.body.Execute(ctx, execution); err != nil {
			return fmt.Errorf("loop %q iteration %d: %w", n.id, iteration, err)
		}
		if execution.Revision() == before {
			return fmt.Errorf("loop %q iteration %d: %w", n.id, iteration, ErrLoopNoProgress)
		}
	}
	return fmt.Errorf("loop %q after %d iterations: %w", n.id, n.maxIterations, ErrLoopLimit)
}

type conditionNode struct {
	id       string
	stateKey string
	expected string
	thenNode Node
	elseNode Node
}

func (n conditionNode) ID() string { return n.id }

func (n conditionNode) Execute(ctx context.Context, execution *Execution) error {
	if err := validNode(n.id, execution); err != nil {
		return err
	}
	if strings.TrimSpace(n.stateKey) == "" || n.thenNode == nil {
		return fmt.Errorf("%w: condition %q requires state key and then node", ErrInvalidNode, n.id)
	}
	value, exists := execution.Value(n.stateKey)
	if exists && fmt.Sprint(value) == n.expected {
		return n.thenNode.Execute(ctx, execution)
	}
	if n.elseNode == nil {
		return nil
	}
	return n.elseNode.Execute(ctx, execution)
}

func validNode(id string, execution *Execution) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("%w: node id is required", ErrInvalidNode)
	}
	if execution == nil {
		return fmt.Errorf("%w: execution is required", ErrInvalidNode)
	}
	return nil
}
