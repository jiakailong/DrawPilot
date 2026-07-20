package eino

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
)

func TestWorkflowRouteClassifierDecodesFencedJSON(t *testing.T) {
	chat := &routeClassifierTestChat{reply: ports.ChatReply{Content: "```json\n{\"intent\":\"complex_generate\",\"confidence\":0.91}\n```"}}
	classifier, err := NewWorkflowRouteClassifier(chat)
	if err != nil {
		t.Fatalf("NewWorkflowRouteClassifier() error = %v", err)
	}
	got, err := classifier.Classify(context.Background(), "请帮我梳理一个复杂审批流程")
	if err != nil {
		t.Fatalf("Classify() error = %v", err)
	}
	if got != (routing.Assessment{Intent: routing.IntentComplexGenerate, Confidence: 0.91, Source: "llm"}) {
		t.Fatalf("assessment = %+v", got)
	}
	if len(chat.messages) != 2 || !strings.Contains(chat.messages[0].Content, "simple_generate") {
		t.Fatalf("messages = %#v, want constrained system prompt", chat.messages)
	}
}

func TestWorkflowRouteClassifierRejectsUnknownIntentAndToolCalls(t *testing.T) {
	for _, reply := range []ports.ChatReply{
		{Content: `{"intent":"delete_database","confidence":0.99}`},
		{Content: `{"intent":"simple_generate","confidence":0.99}`, ToolCalls: []ports.ChatToolCall{{Name: "diagram.generate"}}},
	} {
		classifier, err := NewWorkflowRouteClassifier(&routeClassifierTestChat{reply: reply})
		if err != nil {
			t.Fatalf("NewWorkflowRouteClassifier() error = %v", err)
		}
		_, err = classifier.Classify(context.Background(), "做任何事")
		if err == nil {
			t.Fatalf("Classify() error = nil for %#v", reply)
		}
	}
}

type routeClassifierTestChat struct {
	reply    ports.ChatReply
	messages []ports.ChatMessage
}

func (c *routeClassifierTestChat) Generate(_ context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
	c.messages = append([]ports.ChatMessage(nil), messages...)
	return c.reply, nil
}

func (*routeClassifierTestChat) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent)
	errs := make(chan error)
	close(events)
	close(errs)
	return events, errs
}

func (*routeClassifierTestChat) Tools() []ports.Tool { return nil }
