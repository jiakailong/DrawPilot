package eino

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/ports"
)

func TestWorkflowPlannerDecodesStrictFencedSpec(t *testing.T) {
	chat := &routeClassifierTestChat{reply: ports.ChatReply{Content: "```json\n{\"root\":{\"type\":\"sequential\",\"id\":\"root\",\"children\":[{\"type\":\"agent\",\"id\":\"draw\",\"agent_ref\":\"drawer\"}]}}\n```"}}
	planner, err := NewWorkflowPlanner(chat)
	if err != nil {
		t.Fatalf("NewWorkflowPlanner() error = %v", err)
	}
	spec, err := planner.Plan(context.Background(), "生成一个订单处理流程图")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if spec.Root.Type != "sequential" || len(spec.Root.Children) != 1 || spec.Root.Children[0].AgentRef != "drawer" {
		t.Fatalf("spec = %#v", spec)
	}
	if len(chat.messages) != 2 || !strings.Contains(chat.messages[0].Content, "max_iterations") {
		t.Fatalf("messages = %#v, want constrained planning prompt", chat.messages)
	}
}

func TestWorkflowPlannerRejectsUnknownFieldsAndToolCalls(t *testing.T) {
	cases := []ports.ChatReply{
		{Content: `{"root":{"type":"agent","id":"draw","agent_ref":"drawer","tool":"diagram.generate"}}`},
		{Content: `{"root":{"type":"agent","id":"draw","agent_ref":"drawer"}}`, ToolCalls: []ports.ChatToolCall{{Name: "diagram.generate"}}},
	}
	for _, reply := range cases {
		planner, err := NewWorkflowPlanner(&routeClassifierTestChat{reply: reply})
		if err != nil {
			t.Fatalf("NewWorkflowPlanner() error = %v", err)
		}
		if _, err := planner.Plan(context.Background(), "生成流程图"); err == nil {
			t.Fatalf("Plan() error = nil for %#v", reply)
		}
	}
}
