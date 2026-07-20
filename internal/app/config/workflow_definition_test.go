package config

import (
	"strings"
	"testing"

	"drawpilot/internal/domain/workflow"
)

const validWorkflowYAML = `
workflow-definitions:
  - id: draw
    version: v1
    root:
      type: sequential
      id: draw-root
      children:
        - type: agent
          id: analyze
          agent-ref: agent_analyst
        - type: parallel
          id: drafts
          children:
            - type: agent
              id: draft-a
              agent-ref: agent_drawer
            - type: agent
              id: draft-b
              agent-ref: agent_drawer
        - type: loop
          id: review
          max-iterations: 2
          body:
            type: agent
            id: review-agent
            agent-ref: agent_reviewer
`

func TestLoadWorkflowDefinitionsRejectsLoopWithoutMaximum(t *testing.T) {
	_, err := LoadWorkflowDefinitions([]byte(`
workflow-definitions:
  - id: draw
    version: v1
    root:
      type: loop
      id: repair
      body:
        type: agent
        id: reviewer
        agent-ref: agent_reviewer
`))
	if err == nil || !strings.Contains(err.Error(), "max-iterations") {
		t.Fatalf("LoadWorkflowDefinitions() error = %v, want max-iterations error", err)
	}
}

func TestLoadWorkflowDefinitionsBuildsNestedRuleTree(t *testing.T) {
	definitions, err := LoadWorkflowDefinitions([]byte(validWorkflowYAML))
	if err != nil {
		t.Fatalf("LoadWorkflowDefinitions() error = %v", err)
	}
	if len(definitions) != 1 {
		t.Fatalf("definitions length = %d, want 1", len(definitions))
	}
	if got := definitions[0].Root.ID(); got != "draw-root" {
		t.Fatalf("root ID = %q, want draw-root", got)
	}
	if definitions[0].Digest == "" {
		t.Fatal("definition digest is required")
	}
	root, ok := definitions[0].Root.(workflow.Composite)
	if !ok {
		t.Fatalf("root type = %T, want workflow.Composite", definitions[0].Root)
	}
	loop, ok := root.Children()[2].(workflow.LoopRule)
	if !ok || !loop.IsStatic() {
		t.Fatalf("configured loop = %T, want a static workflow.LoopRule", root.Children()[2])
	}
}

func TestLoadWorkflowDefinitionsRejectsDuplicateNodeIDs(t *testing.T) {
	invalid := strings.Replace(validWorkflowYAML, "id: draft-b", "id: draft-a", 1)
	_, err := LoadWorkflowDefinitions([]byte(invalid))
	if err == nil || !strings.Contains(err.Error(), "duplicate node id") {
		t.Fatalf("LoadWorkflowDefinitions() error = %v, want duplicate node id error", err)
	}
}

func TestLoadAgentTablesKeepsPublishedWorkflowDefinitions(t *testing.T) {
	data := []byte(`
ai:
  agent:
    config:
      tables:
        draw:
          app-name: drawpilot
          agent: {agent-id: draw, agent-name: Draw, agent-desc: desc}
          module:
            ai-api: {base-url: https://example.invalid, api-key: key}
            chat-model: {model: test}
            agents:
              - {name: agent_analyst, instruction: analyze}
            runner: {agent-name: agent_analyst}
            workflow-definitions:
              - id: draw
                version: v1
                root: {type: agent, id: analyze, agent-ref: agent_analyst}
`)
	tables, err := LoadAgentTables(data)
	if err != nil {
		t.Fatalf("LoadAgentTables() error = %v", err)
	}
	definitions := tables["draw"].Module.WorkflowDefinitions
	if len(definitions) != 1 || definitions[0].Root == nil {
		t.Fatalf("workflow definitions = %#v", definitions)
	}
	if _, ok := definitions[0].Root.(workflow.ReferenceNode); !ok {
		t.Fatalf("root type = %T, want workflow.ReferenceNode", definitions[0].Root)
	}
}
