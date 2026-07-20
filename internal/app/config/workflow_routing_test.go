package config

import (
	"strings"
	"testing"
)

func TestLoadAgentTablesRejectsRouteToMissingWorkflowVersion(t *testing.T) {
	_, err := LoadAgentTables([]byte(agentRoutingYAML(`
            workflow-routing:
              - intent: complex_generate
                workflow-id: missing
                workflow-version: v9
                executor: adk_v2
                priority: 10
                enabled: true`)))
	if err == nil || !strings.Contains(err.Error(), "workflow route") {
		t.Fatalf("LoadAgentTables() error = %v, want missing workflow route error", err)
	}
}

func TestLoadAgentTablesRejectsUnsafeDynamicWorkflowBudget(t *testing.T) {
	_, err := LoadAgentTables([]byte(agentRoutingYAML(`
            dynamic-workflow:
              enabled: true
              allowed-agent-refs: [agent_drawer]
              max-depth: 5
              max-nodes: 8
              max-parallelism: 3
              max-loop-iterations: 3`)))
	if err == nil || !strings.Contains(err.Error(), "max-depth") {
		t.Fatalf("LoadAgentTables() error = %v, want max-depth error", err)
	}
}

func TestLoadAgentTablesLoadsStaticWorkflowRoutes(t *testing.T) {
	tables, err := LoadAgentTables([]byte(agentRoutingYAML(`
            workflow-routing:
              - intent: canvas_edit
                workflow-id: drawpilot-react
                workflow-version: v1
                executor: react
                priority: 100
                enabled: true
              - intent: simple_generate
                workflow-id: drawpilot-chat
                workflow-version: v1
                executor: adk_v2
                priority: 100
                enabled: true
            dynamic-workflow:
              enabled: false`)))
	if err != nil {
		t.Fatalf("LoadAgentTables() error = %v", err)
	}
	routes := tables["draw"].Module.WorkflowRouting
	if len(routes) != 2 || routes[0].WorkflowID != "drawpilot-react" || routes[1].Executor != "adk_v2" {
		t.Fatalf("workflow routes = %#v", routes)
	}
}

func agentRoutingYAML(extra string) string {
	return `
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
              - {name: agent_drawer, instruction: draw}
            workflow-definitions:
              - id: drawpilot-chat
                version: v1
                root: {type: agent, id: analyze, agent-ref: agent_analyst}
            runner: {workflow-definition-id: drawpilot-chat, workflow-version: v1}
` + extra + "\n"
}
