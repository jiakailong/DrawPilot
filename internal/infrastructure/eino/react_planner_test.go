package eino

import (
	"context"
	"testing"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/infrastructure/react"
)

func TestReActPlannerBuildsValidatedStyleAction(t *testing.T) {
	planner, err := NewReActPlanner(&routeClassifierTestChat{reply: ports.ChatReply{Content: `{"intent":"modify_style","arguments":{"nodes":[{"id":"approve","label":"审批","style":"fillColor=#ff0000","width":120,"height":60}]}}`}})
	if err != nil {
		t.Fatalf("NewReActPlanner() error = %v", err)
	}
	plan, err := planner.Plan(context.Background(), react.Request{Message: "把审批节点改成红色"})
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Intent != react.IntentModifyStyle || plan.Arguments["nodes"] == nil {
		t.Fatalf("plan = %#v", plan)
	}
}

func TestReActPlannerRejectsUnexpectedArgumentsAndToolCalls(t *testing.T) {
	cases := []ports.ChatReply{
		{Content: `{"intent":"remove_node","arguments":{"node_ids":["a"],"sql":"drop table"}}`},
		{Content: `{"intent":"generate","arguments":{}}`, ToolCalls: []ports.ChatToolCall{{Name: "diagram.generate"}}},
	}
	for _, reply := range cases {
		planner, err := NewReActPlanner(&routeClassifierTestChat{reply: reply})
		if err != nil {
			t.Fatalf("NewReActPlanner() error = %v", err)
		}
		if _, err := planner.Plan(context.Background(), react.Request{Message: "编辑图"}); err == nil {
			t.Fatalf("Plan() error = nil for %#v", reply)
		}
	}
}

func TestReActPlannerPreservesExplicitAPIArgumentsWithoutLLM(t *testing.T) {
	planner, err := NewReActPlanner(&routeClassifierTestChat{})
	if err != nil {
		t.Fatalf("NewReActPlanner() error = %v", err)
	}
	plan, err := planner.Plan(context.Background(), react.Request{
		Message: "删除节点", Arguments: map[string]any{"node_ids": []string{"obsolete"}},
	})
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Intent != react.IntentRemoveNode || plan.Arguments["node_ids"] == nil {
		t.Fatalf("plan = %#v", plan)
	}
}
