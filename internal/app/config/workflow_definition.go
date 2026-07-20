package config

import (
	"fmt"
	"strings"

	"drawpilot/internal/domain/workflow"
	"gopkg.in/yaml.v3"
)

type workflowDefinitionsDocument struct {
	Definitions []workflowDefinitionConfig `yaml:"workflow-definitions"`
}

type workflowDefinitionConfig struct {
	ID      string             `yaml:"id"`
	Version string             `yaml:"version"`
	Root    workflowNodeConfig `yaml:"root"`
}

type workflowNodeConfig struct {
	Type          string               `yaml:"type"`
	ID            string               `yaml:"id"`
	Children      []workflowNodeConfig `yaml:"children"`
	Body          *workflowNodeConfig  `yaml:"body"`
	MaxIterations int                  `yaml:"max-iterations"`
	AgentRef      string               `yaml:"agent-ref"`
	CapabilityRef string               `yaml:"capability-ref"`
	ToolRef       string               `yaml:"tool-ref"`
	StateKey      string               `yaml:"state-key"`
	Equals        string               `yaml:"equals"`
	Then          *workflowNodeConfig  `yaml:"then"`
	Else          *workflowNodeConfig  `yaml:"else"`
}

// LoadWorkflowDefinitions reads a framework-independent recursive rule tree.
// It is intentionally separate from LoadAgentTables so callers can validate a
// candidate publication before adding it to an agent table.
func LoadWorkflowDefinitions(data []byte) ([]workflow.Definition, error) {
	var document workflowDefinitionsDocument
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("parse workflow definitions: %w", err)
	}
	return buildWorkflowDefinitions(document.Definitions)
}

func buildWorkflowDefinitions(configs []workflowDefinitionConfig) ([]workflow.Definition, error) {
	if len(configs) == 0 {
		return nil, nil
	}
	definitions := make([]workflow.Definition, 0, len(configs))
	seenDefinitions := make(map[string]struct{}, len(configs))
	for _, config := range configs {
		id := strings.TrimSpace(config.ID)
		version := strings.TrimSpace(config.Version)
		if id == "" || version == "" {
			return nil, fmt.Errorf("workflow definition id and version are required")
		}
		key := id + ":" + version
		if _, exists := seenDefinitions[key]; exists {
			return nil, fmt.Errorf("duplicate workflow definition %q", key)
		}
		seenDefinitions[key] = struct{}{}

		seenNodes := make(map[string]struct{})
		root, err := buildWorkflowNode(config.Root, seenNodes)
		if err != nil {
			return nil, fmt.Errorf("workflow %q version %q: %w", id, version, err)
		}
		definition, err := workflow.NewDefinition(id, version, root)
		if err != nil {
			return nil, err
		}
		definitions = append(definitions, definition)
	}
	return definitions, nil
}

func buildWorkflowNode(config workflowNodeConfig, seen map[string]struct{}) (workflow.Node, error) {
	nodeType := strings.TrimSpace(config.Type)
	id := strings.TrimSpace(config.ID)
	if nodeType == "" || id == "" {
		return nil, fmt.Errorf("node type and id are required")
	}
	if _, exists := seen[id]; exists {
		return nil, fmt.Errorf("duplicate node id %q", id)
	}
	seen[id] = struct{}{}

	switch nodeType {
	case "sequential", "parallel":
		if len(config.Children) == 0 {
			return nil, fmt.Errorf("%s node %q children are required", nodeType, id)
		}
		children, err := buildWorkflowChildren(config.Children, seen)
		if err != nil {
			return nil, err
		}
		if nodeType == "sequential" {
			return workflow.Sequential(id, children...), nil
		}
		return workflow.Parallel(id, children...), nil
	case "loop":
		if config.MaxIterations <= 0 {
			return nil, fmt.Errorf("loop node %q max-iterations must be positive", id)
		}
		if config.Body == nil {
			return nil, fmt.Errorf("loop node %q body is required", id)
		}
		body, err := buildWorkflowNode(*config.Body, seen)
		if err != nil {
			return nil, err
		}
		return workflow.FixedLoop(id, config.MaxIterations, body), nil
	case "condition":
		if config.Then == nil {
			return nil, fmt.Errorf("condition node %q then is required", id)
		}
		if strings.TrimSpace(config.StateKey) == "" {
			return nil, fmt.Errorf("condition node %q state-key is required", id)
		}
		thenNode, err := buildWorkflowNode(*config.Then, seen)
		if err != nil {
			return nil, err
		}
		var elseNode workflow.Node
		if config.Else != nil {
			elseNode, err = buildWorkflowNode(*config.Else, seen)
			if err != nil {
				return nil, err
			}
		}
		return workflow.Condition(id, config.StateKey, config.Equals, thenNode, elseNode), nil
	case "agent":
		return referencedNode(id, config.AgentRef, workflow.Agent, "agent-ref")
	case "capability":
		return referencedNode(id, config.CapabilityRef, workflow.Capability, "capability-ref")
	case "tool":
		return referencedNode(id, config.ToolRef, workflow.Tool, "tool-ref")
	default:
		return nil, fmt.Errorf("node %q has unsupported type %q", id, nodeType)
	}
}

func buildWorkflowChildren(configs []workflowNodeConfig, seen map[string]struct{}) ([]workflow.Node, error) {
	children := make([]workflow.Node, 0, len(configs))
	for _, childConfig := range configs {
		child, err := buildWorkflowNode(childConfig, seen)
		if err != nil {
			return nil, err
		}
		children = append(children, child)
	}
	return children, nil
}

func referencedNode(id, reference string, constructor func(string, string) workflow.Node, referenceField string) (workflow.Node, error) {
	if strings.TrimSpace(reference) == "" {
		return nil, fmt.Errorf("node %q %s is required", id, referenceField)
	}
	return constructor(id, reference), nil
}
