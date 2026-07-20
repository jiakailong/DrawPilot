package orchestration

import (
	"context"
	"fmt"
	"testing"

	"drawpilot/internal/domain/agent/ports"
	domain "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/infrastructure/diagram"
	"drawpilot/internal/infrastructure/eino"
)

func TestChatPlannerOwnsPlanVersionAndDiagramRequest(t *testing.T) {
	planner, err := NewChatPlanner(&adapterTestChat{replies: []string{
		`{"goal":"订单审批","steps":["分析","执行"],"payload":{"diagram_request":"画订单审批图"}}`,
		`{"goal":"订单审批修订","steps":["重绘"],"payload":{}}`,
	}})
	if err != nil {
		t.Fatalf("NewChatPlanner() error = %v", err)
	}
	plan, err := planner.Analyze(context.Background(), domain.Request{Task: "绘制订单审批流程"})
	if err != nil {
		t.Fatalf("Analyze() error = %v", err)
	}
	if plan.Version != 1 || plan.Payload["diagram_request"] != "画订单审批图" {
		t.Fatalf("plan = %#v", plan)
	}
	replanned, err := planner.Replan(context.Background(), plan, domain.QualityReport{Accepted: false, Feedback: "补审批分支"})
	if err != nil {
		t.Fatalf("Replan() error = %v", err)
	}
	if replanned.Version != 2 || replanned.Payload["diagram_request"] != "画订单审批图" || replanned.Payload["quality_feedback"] != "补审批分支" {
		t.Fatalf("replanned = %#v", replanned)
	}
}

func TestEinoExecutorAndDiagramReviewerProduceAcceptedArtifact(t *testing.T) {
	graph, err := eino.NewDiagramCapabilityGraph(diagram.NewEngine(), eino.SpecGeneratorFunc(func(context.Context, string) (diagram.DiagramSpec, error) {
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	if err != nil {
		t.Fatalf("NewDiagramCapabilityGraph() error = %v", err)
	}
	executor, err := NewEinoExecutor(graph)
	if err != nil {
		t.Fatalf("NewEinoExecutor() error = %v", err)
	}
	reviewer, err := NewDiagramReviewer(diagram.NewEngine())
	if err != nil {
		t.Fatalf("NewDiagramReviewer() error = %v", err)
	}
	execution, err := executor.Execute(context.Background(), domain.Plan{Goal: "订单", Payload: map[string]any{"diagram_request": "订单流程"}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	report, err := reviewer.Review(context.Background(), domain.Plan{}, execution)
	if err != nil || !report.Accepted {
		t.Fatalf("Review() = %#v, %v", report, err)
	}
}

func TestSemanticDiagramReviewerAddsBusinessQualityGateAfterStructuralValidation(t *testing.T) {
	chat := &adapterTestChat{replies: []string{`{"accepted":false,"feedback":"缺少驳回分支","findings":["审批节点没有驳回出口"]}`}}
	reviewer, err := NewSemanticDiagramReviewer(diagram.NewEngine(), chat)
	if err != nil {
		t.Fatalf("NewSemanticDiagramReviewer() error = %v", err)
	}
	spec := diagram.DiagramSpec{Nodes: []diagram.Node{
		{ID: "submit", Label: "提交", Width: 120, Height: 60},
		{ID: "approve", Label: "审批", Width: 120, Height: 60},
	}}
	xml, err := diagram.NewEngine().RenderXML(spec)
	if err != nil {
		t.Fatalf("RenderXML() error = %v", err)
	}

	report, err := reviewer.Review(context.Background(), domain.Plan{
		Goal:    "订单审批流程必须包含通过和驳回分支",
		Steps:   []string{"需求分析", "绘图执行", "质量审查"},
		Payload: map[string]any{"diagram_request": "订单审批流程"},
	}, domain.ExecutionResult{Artifact: map[string]any{"diagram_spec": spec, "drawio_xml": xml}})
	if err != nil {
		t.Fatalf("Review() error = %v", err)
	}
	if report.Accepted || report.Feedback != "缺少驳回分支" || len(report.Findings) != 1 {
		t.Fatalf("report = %#v", report)
	}
}

func TestPlanExecuteReplanUsesSemanticFeedbackToProduceAcceptedBusinessFlow(t *testing.T) {
	chat := &scriptedAdapterChat{replies: []ports.ChatReply{
		{Content: `{"goal":"订单审批流程","steps":["需求分析","绘图执行","质量审查"],"payload":{"diagram_request":"订单审批流程，必须包含通过和驳回分支"}}`},
		{Content: `{"name":"订单审批","nodes":[{"id":"submit","label":"提交","width":120,"height":60},{"id":"approve","label":"审批","width":120,"height":60}],"edges":[{"id":"to_approve","source":"submit","target":"approve"}]}`},
		{Content: `{"accepted":false,"feedback":"缺少驳回分支","findings":["审批节点没有驳回出口"]}`},
		{Content: `{"goal":"订单审批流程（补充分支）","steps":["补充驳回分支","绘图执行","质量审查"],"payload":{"diagram_request":"订单审批流程，包含通过和驳回分支"}}`},
		{Content: `{"name":"订单审批","nodes":[{"id":"submit","label":"提交","width":120,"height":60},{"id":"approve","label":"审批","width":120,"height":60},{"id":"reject","label":"驳回","width":120,"height":60}],"edges":[{"id":"to_approve","source":"submit","target":"approve"},{"id":"to_reject","source":"approve","target":"reject"}]}`},
		{Content: `{"accepted":true,"feedback":"业务分支覆盖完整","findings":[]}`},
	}}
	planner, err := NewChatPlanner(chat)
	if err != nil {
		t.Fatalf("NewChatPlanner() error = %v", err)
	}
	generator, err := eino.NewChatSpecGenerator(chat)
	if err != nil {
		t.Fatalf("NewChatSpecGenerator() error = %v", err)
	}
	graph, err := eino.NewDiagramCapabilityGraph(diagram.NewEngine(), generator)
	if err != nil {
		t.Fatalf("NewDiagramCapabilityGraph() error = %v", err)
	}
	executor, err := NewEinoExecutor(graph)
	if err != nil {
		t.Fatalf("NewEinoExecutor() error = %v", err)
	}
	reviewer, err := NewSemanticDiagramReviewer(diagram.NewEngine(), chat)
	if err != nil {
		t.Fatalf("NewSemanticDiagramReviewer() error = %v", err)
	}
	orchestrator, err := domain.New(planner, executor, reviewer, 1)
	if err != nil {
		t.Fatalf("orchestration.New() error = %v", err)
	}

	result, err := orchestrator.Run(context.Background(), domain.Request{Task: "绘制订单审批流程"})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !result.Quality.Accepted || result.Attempts != 2 || result.Plan.Version != 2 || len(result.Execution.Artifact) == 0 {
		t.Fatalf("result = %#v", result)
	}
}

type adapterTestChat struct {
	replies []string
	index   int
}

func (c *adapterTestChat) Generate(context.Context, []ports.ChatMessage) (ports.ChatReply, error) {
	reply := c.replies[c.index]
	c.index++
	return ports.ChatReply{Content: reply}, nil
}

func (*adapterTestChat) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent)
	errs := make(chan error)
	close(events)
	close(errs)
	return events, errs
}

func (*adapterTestChat) Tools() []ports.Tool { return nil }

type scriptedAdapterChat struct {
	replies []ports.ChatReply
	index   int
}

func (c *scriptedAdapterChat) Generate(_ context.Context, _ []ports.ChatMessage) (ports.ChatReply, error) {
	if c.index >= len(c.replies) {
		return ports.ChatReply{}, fmt.Errorf("unexpected model request %d", c.index+1)
	}
	reply := c.replies[c.index]
	c.index++
	return reply, nil
}

func (*scriptedAdapterChat) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent)
	errs := make(chan error)
	close(events)
	close(errs)
	return events, errs
}

func (*scriptedAdapterChat) Tools() []ports.Tool { return nil }
