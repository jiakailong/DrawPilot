package routing

import (
	"context"
	"fmt"
	"strings"

	"drawpilot/internal/domain/workflow"
)

const (
	maxDynamicDepth          = 4
	maxDynamicNodes          = 8
	maxDynamicParallelism    = 3
	maxDynamicLoopIterations = 3
)

// DynamicPolicy is the immutable, server-owned boundary applied to a
// model-proposed workflow. It intentionally has no tool or capability list:
// the first dynamic version may compose only already-configured agents.
type DynamicPolicy struct {
	AllowedAgentRefs  []string
	MaxDepth          int
	MaxNodes          int
	MaxParallelism    int
	MaxLoopIterations int
}

// WorkflowSpec is the strict JSON shape an LLM is permitted to propose. It is
// declarative only; conversion to an executable workflow happens after all
// references and resource limits have been checked by ToDefinition.
type WorkflowSpec struct {
	Root WorkflowNodeSpec `json:"root"`
}

// WorkflowPlanner is the domain port for the optional LLM planner. The
// returned spec is still untrusted until ToDefinition validates it against a
// server-owned DynamicPolicy.
type WorkflowPlanner interface {
	Plan(context.Context, string) (WorkflowSpec, error)
}

type WorkflowNodeSpec struct {
	Type          string             `json:"type"`
	ID            string             `json:"id"`
	Children      []WorkflowNodeSpec `json:"children,omitempty"`
	Body          *WorkflowNodeSpec  `json:"body,omitempty"`
	MaxIterations int                `json:"max_iterations,omitempty"`
	AgentRef      string             `json:"agent_ref,omitempty"`
}

// ToDefinition validates the untrusted specification and then converts it to
// DrawPilot's framework-neutral rule tree. The result can be compiled by ADK
// v2 but is never published into the static configuration registry.
func (s WorkflowSpec) ToDefinition(id, version string, policy DynamicPolicy) (workflow.Definition, error) {
	if err := validateDynamicPolicy(policy); err != nil {
		return workflow.Definition{}, err
	}
	state := specValidationState{
		policy:  policy,
		allowed: allowedAgentRefs(policy.AllowedAgentRefs),
		seenIDs: make(map[string]struct{}),
	}
	root, err := state.buildNode(s.Root, 1)
	if err != nil {
		return workflow.Definition{}, err
	}
	definition, err := workflow.NewDefinition(strings.TrimSpace(id), strings.TrimSpace(version), root)
	if err != nil {
		return workflow.Definition{}, fmt.Errorf("create dynamic workflow definition: %w", err)
	}
	return definition, nil
}

type specValidationState struct {
	policy  DynamicPolicy
	allowed map[string]struct{}
	seenIDs map[string]struct{}
	nodes   int
}

func (s *specValidationState) buildNode(spec WorkflowNodeSpec, depth int) (workflow.Node, error) {
	if depth > s.policy.MaxDepth {
		return nil, fmt.Errorf("dynamic workflow depth %d exceeds max depth %d", depth, s.policy.MaxDepth)
	}
	s.nodes++
	if s.nodes > s.policy.MaxNodes {
		return nil, fmt.Errorf("dynamic workflow node count %d exceeds max nodes %d", s.nodes, s.policy.MaxNodes)
	}
	typeName := strings.TrimSpace(spec.Type)
	id := strings.TrimSpace(spec.ID)
	if typeName == "" || id == "" {
		return nil, fmt.Errorf("dynamic workflow node type and id are required")
	}
	if _, duplicate := s.seenIDs[id]; duplicate {
		return nil, fmt.Errorf("dynamic workflow contains duplicate node id %q", id)
	}
	s.seenIDs[id] = struct{}{}

	switch typeName {
	case "sequential", "parallel":
		if spec.Body != nil || spec.MaxIterations != 0 || strings.TrimSpace(spec.AgentRef) != "" {
			return nil, fmt.Errorf("%s node %q may contain only children", typeName, id)
		}
		if len(spec.Children) == 0 {
			return nil, fmt.Errorf("%s node %q children are required", typeName, id)
		}
		if typeName == "parallel" && len(spec.Children) > s.policy.MaxParallelism {
			return nil, fmt.Errorf("parallelism %d exceeds max parallelism %d", len(spec.Children), s.policy.MaxParallelism)
		}
		children := make([]workflow.Node, 0, len(spec.Children))
		for _, childSpec := range spec.Children {
			child, err := s.buildNode(childSpec, depth+1)
			if err != nil {
				return nil, err
			}
			children = append(children, child)
		}
		if typeName == "sequential" {
			return workflow.Sequential(id, children...), nil
		}
		return workflow.Parallel(id, children...), nil
	case "loop":
		if len(spec.Children) != 0 || strings.TrimSpace(spec.AgentRef) != "" {
			return nil, fmt.Errorf("loop node %q may contain only body and max_iterations", id)
		}
		if spec.Body == nil {
			return nil, fmt.Errorf("loop node %q body is required", id)
		}
		if spec.MaxIterations < 1 || spec.MaxIterations > s.policy.MaxLoopIterations {
			return nil, fmt.Errorf("loop node %q max_iterations must be between 1 and %d", id, s.policy.MaxLoopIterations)
		}
		body, err := s.buildNode(*spec.Body, depth+1)
		if err != nil {
			return nil, err
		}
		return workflow.FixedLoop(id, spec.MaxIterations, body), nil
	case "agent":
		if len(spec.Children) != 0 || spec.Body != nil || spec.MaxIterations != 0 {
			return nil, fmt.Errorf("agent node %q may contain only agent_ref", id)
		}
		agentRef := strings.TrimSpace(spec.AgentRef)
		if agentRef == "" {
			return nil, fmt.Errorf("agent node %q agent_ref is required", id)
		}
		if _, allowed := s.allowed[agentRef]; !allowed {
			return nil, fmt.Errorf("agent_ref %q is not allowed", agentRef)
		}
		return workflow.Agent(id, agentRef), nil
	default:
		return nil, fmt.Errorf("dynamic workflow node %q has unsupported type %q", id, typeName)
	}
}

func validateDynamicPolicy(policy DynamicPolicy) error {
	if policy.MaxDepth < 1 || policy.MaxDepth > maxDynamicDepth {
		return fmt.Errorf("dynamic workflow max depth must be between 1 and %d", maxDynamicDepth)
	}
	if policy.MaxNodes < 1 || policy.MaxNodes > maxDynamicNodes {
		return fmt.Errorf("dynamic workflow max nodes must be between 1 and %d", maxDynamicNodes)
	}
	if policy.MaxParallelism < 1 || policy.MaxParallelism > maxDynamicParallelism {
		return fmt.Errorf("dynamic workflow max parallelism must be between 1 and %d", maxDynamicParallelism)
	}
	if policy.MaxLoopIterations < 1 || policy.MaxLoopIterations > maxDynamicLoopIterations {
		return fmt.Errorf("dynamic workflow max loop iterations must be between 1 and %d", maxDynamicLoopIterations)
	}
	if len(policy.AllowedAgentRefs) == 0 {
		return fmt.Errorf("dynamic workflow allowed agent refs are required")
	}
	seen := make(map[string]struct{}, len(policy.AllowedAgentRefs))
	for _, raw := range policy.AllowedAgentRefs {
		name := strings.TrimSpace(raw)
		if name == "" {
			return fmt.Errorf("dynamic workflow allowed agent refs cannot contain an empty value")
		}
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("dynamic workflow allowed agent refs contains duplicate %q", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

func allowedAgentRefs(refs []string) map[string]struct{} {
	allowed := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		allowed[strings.TrimSpace(ref)] = struct{}{}
	}
	return allowed
}
