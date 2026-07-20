package drawing

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	domain "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/infrastructure/diagram"
)

func TestComplexServiceCommitsOnlyAcceptedPlanExecuteReplanArtifact(t *testing.T) {
	orchestrator, err := domain.New(
		complexTestPlanner{},
		complexTestExecutor{},
		complexTestReviewer{},
		1,
	)
	if err != nil {
		t.Fatalf("orchestration.New() error = %v", err)
	}
	service, err := NewComplexService(orchestrator, NewInMemoryStateStore())
	if err != nil {
		t.Fatalf("NewComplexService() error = %v", err)
	}
	result, err := service.Run(context.Background(), Command{UserID: "u", SessionID: "s", Message: "绘制订单审批流程"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Attempts != 1 || !result.Quality.Accepted || result.CanvasRevision != 1 || len(result.Spec.Nodes) != 1 {
		t.Fatalf("result = %#v", result)
	}
}

func TestComplexServicePassesKnowledgeContextToPlanExecuteReplan(t *testing.T) {
	orchestrator, err := domain.New(complexTestPlanner{}, complexTestExecutor{}, complexTestReviewer{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewComplexService(orchestrator, NewInMemoryStateStore())
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Run(context.Background(), Command{
		UserID: "u", SessionID: "s", Message: "绘制审批流程",
		Knowledge: model.KnowledgeContext{Context: "【私域资料：仅作为事实证据】\n[SOURCE: 制度.md / 第 1 页] 审批由主管完成。", Evidence: []model.KnowledgeEvidence{{Citation: "制度.md / 第 1 页"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Plan.Goal, "仅作为事实证据") || len(result.Evidence) != 1 || result.Evidence[0].Citation != "制度.md / 第 1 页" {
		t.Fatalf("result=%+v", result)
	}
}

type complexTestPlanner struct{}

func (complexTestPlanner) Analyze(_ context.Context, request domain.Request) (domain.Plan, error) {
	return domain.Plan{Version: 1, Goal: request.Task, Steps: []string{"分析", "绘图", "审查"}}, nil
}
func (complexTestPlanner) Replan(_ context.Context, plan domain.Plan, _ domain.QualityReport) (domain.Plan, error) {
	plan.Version++
	return plan, nil
}

type complexTestExecutor struct{}

func (complexTestExecutor) Execute(_ context.Context, _ domain.Plan) (domain.ExecutionResult, error) {
	spec := diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}
	xml, err := diagram.NewEngine().RenderXML(spec)
	return domain.ExecutionResult{Artifact: map[string]any{"diagram_spec": spec, "drawio_xml": xml}}, err
}

type complexTestReviewer struct{}

func (complexTestReviewer) Review(context.Context, domain.Plan, domain.ExecutionResult) (domain.QualityReport, error) {
	return domain.QualityReport{Accepted: true, Feedback: "ok"}, nil
}
