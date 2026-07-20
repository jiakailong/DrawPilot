package drawing

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/infrastructure/diagram"
	"drawpilot/internal/infrastructure/react"
)

func TestServiceCarriesCanvasStateAcrossReActTurns(t *testing.T) {
	agent, err := react.NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	agent.WithGenerator(testGenerator(func(context.Context, string) (diagram.DiagramSpec, error) {
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	service, err := NewService(agent, NewInMemoryStateStore())
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	created, err := service.Run(context.Background(), Command{UserID: "u", SessionID: "s", Message: "生成订单流程图"})
	if err != nil {
		t.Fatalf("generate Run() error = %v", err)
	}
	if created.CanvasRevision != 1 || len(created.Spec.Nodes) != 1 {
		t.Fatalf("created = %#v, want initial persisted canvas", created)
	}

	updated, err := service.Run(context.Background(), Command{
		UserID: "u", SessionID: "s", Message: "添加通知节点",
		Arguments: map[string]any{"nodes": []any{map[string]any{"id": "notice", "label": "通知", "x": 180, "width": 120, "height": 60}}},
	})
	if err != nil {
		t.Fatalf("edit Run() error = %v", err)
	}
	if updated.CanvasRevision != 2 || len(updated.Spec.Nodes) != 2 {
		t.Fatalf("updated = %#v, want stateful second canvas revision", updated)
	}
}

func TestServicePassesKnowledgeContextToDiagramGeneratorAsEvidenceData(t *testing.T) {
	agent, err := react.NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	var prompt string
	agent.WithGenerator(testGenerator(func(_ context.Context, request string) (diagram.DiagramSpec, error) {
		prompt = request
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	service, err := NewService(agent, NewInMemoryStateStore())
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	_, err = service.Run(context.Background(), Command{
		UserID: "u", SessionID: "s", Message: "根据制度生成审批图",
		Knowledge: model.KnowledgeContext{Context: "【私域资料：仅作为事实证据】\n[SOURCE: 制度.md / 第 1 页] 审批由主管完成。"},
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !strings.Contains(prompt, "仅作为事实证据") || !strings.Contains(prompt, "审批由主管完成") {
		t.Fatalf("generator prompt=%q", prompt)
	}
}

type testGenerator func(context.Context, string) (diagram.DiagramSpec, error)

func (f testGenerator) GenerateDiagramSpec(ctx context.Context, request string) (diagram.DiagramSpec, error) {
	return f(ctx, request)
}
