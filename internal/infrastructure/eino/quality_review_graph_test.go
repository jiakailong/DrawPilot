package eino

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/infrastructure/diagram"
)

func TestSemanticQualityGraphReturnsBusinessRejectionFeedback(t *testing.T) {
	chat := &routeClassifierTestChat{reply: ports.ChatReply{Content: `{"accepted":false,"feedback":"缺少驳回分支","findings":["审批节点没有驳回出口"]}`}}
	graph, err := NewSemanticQualityGraph(chat)
	if err != nil {
		t.Fatalf("NewSemanticQualityGraph() error = %v", err)
	}

	report, err := graph.Review(context.Background(), QualityReviewInput{
		Task:     "绘制订单审批流程，必须包含通过和驳回分支",
		PlanGoal: "订单审批",
		Steps:    []string{"需求分析", "绘图执行", "质量审查"},
		Spec: diagram.DiagramSpec{Nodes: []diagram.Node{
			{ID: "submit", Label: "提交", Width: 120, Height: 60},
			{ID: "approve", Label: "审批", Width: 120, Height: 60},
		}},
	})
	if err != nil {
		t.Fatalf("Review() error = %v", err)
	}
	if report.Accepted || report.Feedback != "缺少驳回分支" || len(report.Findings) != 1 {
		t.Fatalf("report = %#v", report)
	}
	if len(chat.messages) != 2 || chat.messages[0].Role != ports.ChatRoleSystem || !strings.Contains(chat.messages[0].Content, "业务语义质量审查") || !strings.Contains(chat.messages[1].Content, "订单审批流程") {
		t.Fatalf("messages = %#v", chat.messages)
	}
}

func TestSemanticQualityGraphRejectsMalformedOrToolCallingReview(t *testing.T) {
	for _, reply := range []ports.ChatReply{
		{Content: `{"accepted":true,"feedback":"ok","findings":[],"extra":true}`},
		{Content: `{"accepted":true,"feedback":"ok","findings":[]}`, ToolCalls: []ports.ChatToolCall{{Name: "diagram.generate"}}},
	} {
		graph, err := NewSemanticQualityGraph(&routeClassifierTestChat{reply: reply})
		if err != nil {
			t.Fatalf("NewSemanticQualityGraph() error = %v", err)
		}
		_, err = graph.Review(context.Background(), QualityReviewInput{Task: "绘制流程", Spec: diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}})
		if err == nil {
			t.Fatalf("Review() error = nil for %#v", reply)
		}
	}
}
