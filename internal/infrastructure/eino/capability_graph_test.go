package eino

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/execution"
	"drawpilot/internal/infrastructure/diagram"
)

func TestCapabilityGraphBuildsValidatedDiagramOutcomeAndPatch(t *testing.T) {
	graph, err := NewDiagramCapabilityGraph(diagram.NewEngine(), SpecGeneratorFunc(func(_ context.Context, prompt string) (diagram.DiagramSpec, error) {
		if !strings.Contains(prompt, "订单处理") {
			t.Fatalf("generator prompt = %q, want normalized request", prompt)
		}
		return diagram.DiagramSpec{
			Name: "订单处理",
			Nodes: []diagram.Node{
				{ID: "start", Label: "开始", Width: 120, Height: 60},
				{ID: "finish", Label: "完成", X: 220, Width: 120, Height: 60},
			},
			Edges: []diagram.Edge{{ID: "flow", Source: "start", Target: "finish"}},
		}, nil
	}))
	if err != nil {
		t.Fatalf("NewDiagramCapabilityGraph() error = %v", err)
	}

	outcome, err := graph.Invoke(context.Background(), CapabilityInput{Request: "绘制订单处理流程"})
	if err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if !strings.Contains(outcome.OptimizedPrompt, "DiagramSpec") {
		t.Fatalf("OptimizedPrompt = %q, want structured-output instruction", outcome.OptimizedPrompt)
	}
	if !strings.HasPrefix(outcome.XML, "<mxfile") {
		t.Fatalf("XML = %q, want draw.io mxfile", outcome.XML)
	}
	if outcome.Patch.Namespace != execution.NamespaceCanonical {
		t.Fatalf("Patch.Namespace = %q, want canonical", outcome.Patch.Namespace)
	}
	if _, ok := outcome.Patch.Values["diagram_spec"]; !ok {
		t.Fatalf("Patch.Values = %#v, want diagram_spec", outcome.Patch.Values)
	}
}

func TestCapabilityGraphRejectsInvalidModelDiagramSpec(t *testing.T) {
	graph, err := NewDiagramCapabilityGraph(diagram.NewEngine(), SpecGeneratorFunc(func(context.Context, string) (diagram.DiagramSpec, error) {
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "broken", Width: 0, Height: 20}}}, nil
	}))
	if err != nil {
		t.Fatalf("NewDiagramCapabilityGraph() error = %v", err)
	}
	_, err = graph.Invoke(context.Background(), CapabilityInput{Request: "broken"})
	if err == nil || !strings.Contains(err.Error(), "diagram validation") {
		t.Fatalf("Invoke() error = %v, want diagram validation error", err)
	}
}

func TestCapabilityGraphExposesReActStructuredGeneratorContract(t *testing.T) {
	graph, err := NewDiagramCapabilityGraph(diagram.NewEngine(), SpecGeneratorFunc(func(context.Context, string) (diagram.DiagramSpec, error) {
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	if err != nil {
		t.Fatalf("NewDiagramCapabilityGraph() error = %v", err)
	}
	spec, err := graph.GenerateDiagramSpec(context.Background(), "生成订单流程图")
	if err != nil {
		t.Fatalf("GenerateDiagramSpec() error = %v", err)
	}
	if len(spec.Nodes) != 1 || spec.Nodes[0].ID != "start" {
		t.Fatalf("spec = %#v", spec)
	}
}
