package adkv2

import (
	"fmt"
	"iter"
	"strings"

	"drawpilot/internal/domain/workflow"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/workflowagents/loopagent"
	"google.golang.org/adk/v2/agent/workflowagents/parallelagent"
	"google.golang.org/adk/v2/agent/workflowagents/sequentialagent"
	"google.golang.org/adk/v2/session"
)

// Bindings resolves framework-independent leaves into real ADK v2 agents.
// A caller must explicitly bind every reference kind; the compiler never
// infers a tool or capability from an arbitrary configured name.
type Bindings struct {
	Agents       map[string]adkagent.Agent
	Capabilities map[string]adkagent.Agent
	Tools        map[string]adkagent.Agent
}

// Compiler turns a versioned DrawPilot rule tree into real Google ADK v2
// SequentialAgent, ParallelAgent and LoopAgent instances.
type Compiler struct {
	bindings Bindings
}

func NewCompiler(bindings Bindings) Compiler {
	return Compiler{bindings: bindings}
}

func (c Compiler) Compile(definition workflow.Definition) (adkagent.Agent, error) {
	if strings.TrimSpace(definition.ID) == "" || definition.Root == nil {
		return nil, fmt.Errorf("workflow definition is required")
	}
	root, err := c.compileNode(definition.Root)
	if err != nil {
		return nil, fmt.Errorf("compile workflow %q version %q: %w", definition.ID, definition.Version, err)
	}
	return root, nil
}

func (c Compiler) compileNode(node workflow.Node) (adkagent.Agent, error) {
	if node == nil {
		return nil, fmt.Errorf("workflow node is required")
	}
	if reference, ok := node.(workflow.ReferenceNode); ok {
		return c.resolveReference(reference)
	}
	if loop, ok := node.(workflow.LoopRule); ok {
		if !loop.IsStatic() {
			return nil, fmt.Errorf("loop %q has a dynamic predicate and cannot be compiled as an ADK LoopAgent", node.ID())
		}
		child, err := c.compileNode(loop.Body())
		if err != nil {
			return nil, err
		}
		compiled, err := loopagent.New(loopagent.Config{
			MaxIterations: uint(loop.MaxIterations()),
			AgentConfig: adkagent.Config{
				Name:      node.ID(),
				SubAgents: []adkagent.Agent{child},
			},
		})
		if err != nil {
			return nil, fmt.Errorf("create ADK LoopAgent %q: %w", node.ID(), err)
		}
		return compiled, nil
	}
	if composite, ok := node.(workflow.Composite); ok {
		children := composite.Children()
		compiledChildren := make([]adkagent.Agent, 0, len(children))
		for _, child := range children {
			compiled, err := c.compileNode(child)
			if err != nil {
				return nil, err
			}
			compiledChildren = append(compiledChildren, compiled)
		}
		config := adkagent.Config{Name: node.ID(), SubAgents: compiledChildren}
		switch composite.Composition() {
		case workflow.CompositionSequential:
			compiled, err := sequentialagent.New(sequentialagent.Config{AgentConfig: config})
			if err != nil {
				return nil, fmt.Errorf("create ADK SequentialAgent %q: %w", node.ID(), err)
			}
			return compiled, nil
		case workflow.CompositionParallel:
			compiled, err := parallelagent.New(parallelagent.Config{AgentConfig: config})
			if err != nil {
				return nil, fmt.Errorf("create ADK ParallelAgent %q: %w", node.ID(), err)
			}
			return compiled, nil
		default:
			return nil, fmt.Errorf("workflow composite %q has unsupported composition %q", node.ID(), composite.Composition())
		}
	}
	return nil, fmt.Errorf("workflow node %q type %T is not supported by the ADK v2 compiler", node.ID(), node)
}

func (c Compiler) resolveReference(reference workflow.ReferenceNode) (adkagent.Agent, error) {
	var bindings map[string]adkagent.Agent
	switch reference.ReferenceKind() {
	case workflow.ReferenceAgent:
		bindings = c.bindings.Agents
	case workflow.ReferenceCapability:
		bindings = c.bindings.Capabilities
	case workflow.ReferenceTool:
		bindings = c.bindings.Tools
	default:
		return nil, fmt.Errorf("workflow node %q has unsupported reference kind %q", reference.ID(), reference.ReferenceKind())
	}
	resolved := bindings[reference.Reference()]
	if resolved == nil {
		return nil, fmt.Errorf("workflow node %q: %s reference %q is not bound", reference.ID(), reference.ReferenceKind(), reference.Reference())
	}
	// A rule may intentionally reference the same capability more than once
	// (for example, two draft candidates both invoke agent_drawer). ADK agent
	// trees require unique child instances/names, so retain the target as the
	// executable implementation behind a rule-node proxy instead of inserting
	// the same target agent twice into the tree.
	proxy, err := adkagent.New(adkagent.Config{
		Name:        reference.ID(),
		Description: resolved.Description(),
		Run: func(ctx adkagent.InvocationContext) iter.Seq2[*session.Event, error] {
			return resolved.Run(ctx)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK reference proxy %q: %w", reference.ID(), err)
	}
	return proxy, nil
}
