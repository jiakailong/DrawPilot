package react

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/execution"
	"drawpilot/internal/infrastructure/diagram"
)

func TestAgentRoutesAddNodeAndProposesValidatedCanvasPatch(t *testing.T) {
	agent, err := NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	base := diagram.DiagramSpec{
		Name:  "订单",
		Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}},
	}
	envelope := execution.NewEnvelope(execution.Identity{SessionID: "s", InvocationID: "i", NodeID: "react"}, execution.Snapshot{
		CanvasRevision: 4,
		State:          map[string]any{"diagram_spec": base},
	}, map[string]any{"message": "添加通知节点"})

	result, err := agent.Run(context.Background(), envelope, Request{
		Message: "添加通知节点",
		Arguments: map[string]any{
			"nodes": []any{map[string]any{"id": "notify", "label": "通知", "x": 200, "width": 120, "height": 60}},
		},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Intent != IntentAddNode || len(result.Spec.Nodes) != 2 {
		t.Fatalf("result = %#v, want add-node result with two nodes", result)
	}
	if !strings.HasPrefix(result.XML, "<mxfile") {
		t.Fatalf("XML = %q, want Draw.io XML", result.XML)
	}
	if len(result.Trace) != 1 || result.Trace[0].Action != "canvas.add_nodes" {
		t.Fatalf("Trace = %#v, want ReAct add-node action", result.Trace)
	}
	patches := envelope.Patches()
	if len(patches) != 1 || patches[0].Namespace != execution.NamespaceCanonical {
		t.Fatalf("patches = %#v, want one canonical patch", patches)
	}
	if got := patches[0].Values["canvas_revision"]; got != uint64(5) {
		t.Fatalf("canvas_revision = %#v, want 5", got)
	}
}

func TestAgentRoutesTemplateSearchWithoutMutatingCanvas(t *testing.T) {
	agent, err := NewAgent(diagram.NewEngine(), []Template{{ID: "business-flow", Name: "业务流程图", Keywords: []string{"业务", "流程"}}})
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	envelope := execution.NewEnvelope(execution.Identity{SessionID: "s", InvocationID: "i", NodeID: "react"}, execution.Snapshot{}, map[string]any{"message": "检索业务流程模板"})

	result, err := agent.Run(context.Background(), envelope, Request{Message: "检索业务流程模板"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Intent != IntentTemplateSearch || result.Mutated {
		t.Fatalf("result = %#v, want non-mutating template-search result", result)
	}
	if len(result.Templates) != 1 || result.Templates[0].ID != "business-flow" {
		t.Fatalf("templates = %#v, want business-flow", result.Templates)
	}
}

func TestAgentUsesStructuredGeneratorForNaturalLanguageGenerate(t *testing.T) {
	agent, err := NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	agent.WithGenerator(generatorFunc(func(_ context.Context, request string) (diagram.DiagramSpec, error) {
		if request != "生成订单流程图" {
			t.Fatalf("generator request = %q", request)
		}
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	envelope := execution.NewEnvelope(execution.Identity{SessionID: "s", InvocationID: "i", NodeID: "react"}, execution.Snapshot{}, map[string]any{"message": "生成订单流程图"})

	result, err := agent.Run(context.Background(), envelope, Request{Message: "生成订单流程图"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Intent != IntentGenerate || !result.Mutated || len(result.Spec.Nodes) != 1 {
		t.Fatalf("result = %#v, want generator-backed drawing result", result)
	}
}

func TestAgentProvidesSnapshotCanvasToStructuredPlanner(t *testing.T) {
	agent, err := NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	var plannerCanvas *diagram.DiagramSpec
	agent.WithPlanner(plannerFunc(func(_ context.Context, request Request) (Plan, error) {
		plannerCanvas = request.Canvas
		return Plan{Intent: IntentModifyStyle, Arguments: map[string]any{
			"nodes": []any{map[string]any{"id": "approve", "label": "审批", "style": "fillColor=#ff0000", "width": 120, "height": 60}},
		}}, nil
	}))
	base := diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "approve", Label: "审批", Width: 120, Height: 60}}}
	envelope := execution.NewEnvelope(execution.Identity{SessionID: "s", InvocationID: "i", NodeID: "react"}, execution.Snapshot{State: map[string]any{"diagram_spec": base}}, map[string]any{"message": "改成红色"})
	if _, err := agent.Run(context.Background(), envelope, Request{Message: "把审批节点改成红色"}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if plannerCanvas == nil || len(plannerCanvas.Nodes) != 1 || plannerCanvas.Nodes[0].ID != "approve" {
		t.Fatalf("planner canvas = %#v", plannerCanvas)
	}
}

func TestAgentRejectsCanonicalPatchFromParallelBranch(t *testing.T) {
	agent, err := NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	envelope := execution.NewEnvelope(execution.Identity{SessionID: "s", InvocationID: "i", NodeID: "react", BranchPath: "parallel/draft"}, execution.Snapshot{}, map[string]any{"message": "生成流程图"})
	_, err = agent.Run(context.Background(), envelope, Request{
		Message: "生成流程图",
		Arguments: map[string]any{
			"spec": map[string]any{"nodes": []any{map[string]any{"id": "start", "label": "开始", "width": 120, "height": 60}}},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "parallel branch cannot propose canonical") {
		t.Fatalf("Run() error = %v, want branch patch rejection", err)
	}
}

func TestKeywordPlannerClassifiesDrawingIntents(t *testing.T) {
	planner := KeywordPlanner{}
	for _, test := range []struct {
		message string
		want    Intent
	}{
		{"新增一个审批节点", IntentAddNode},
		{"删除失败节点", IntentRemoveNode},
		{"调整审批连线", IntentAdjustEdge},
		{"修改节点样式为蓝色", IntentModifyStyle},
		{"搜索业务流程模板", IntentTemplateSearch},
		{"生成一个订单流程图", IntentGenerate},
	} {
		plan, err := planner.Plan(context.Background(), Request{Message: test.message})
		if err != nil || plan.Intent != test.want {
			t.Fatalf("Plan(%q) = %#v, %v; want %q", test.message, plan, err, test.want)
		}
	}
}

type generatorFunc func(context.Context, string) (diagram.DiagramSpec, error)

func (f generatorFunc) GenerateDiagramSpec(ctx context.Context, request string) (diagram.DiagramSpec, error) {
	return f(ctx, request)
}

type plannerFunc func(context.Context, Request) (Plan, error)

func (f plannerFunc) Plan(ctx context.Context, request Request) (Plan, error) { return f(ctx, request) }
