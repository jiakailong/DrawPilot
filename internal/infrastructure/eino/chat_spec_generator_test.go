package eino

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/ports"
)

func TestChatSpecGeneratorRequestsStrictJSONAndDecodesDiagramSpec(t *testing.T) {
	chat := &specGeneratorTestChat{reply: `{"name":"订单流程","nodes":[{"id":"start","label":"开始","width":120,"height":60}]}`}
	generator, err := NewChatSpecGenerator(chat)
	if err != nil {
		t.Fatalf("NewChatSpecGenerator() error = %v", err)
	}
	spec, err := generator.GenerateSpec(context.Background(), "图表需求：订单流程")
	if err != nil {
		t.Fatalf("GenerateSpec() error = %v", err)
	}
	if len(spec.Nodes) != 1 || spec.Nodes[0].ID != "start" {
		t.Fatalf("spec = %#v", spec)
	}
	if len(chat.messages) != 2 || chat.messages[0].Role != ports.ChatRoleSystem || !strings.Contains(chat.messages[0].Content, "DiagramSpec") {
		t.Fatalf("messages = %#v, want strict DiagramSpec system prompt", chat.messages)
	}
}

func TestChatSpecGeneratorRejectsNonJSONObject(t *testing.T) {
	generator, err := NewChatSpecGenerator(&specGeneratorTestChat{reply: "<mxfile/>"})
	if err != nil {
		t.Fatalf("NewChatSpecGenerator() error = %v", err)
	}
	_, err = generator.GenerateSpec(context.Background(), "图表需求")
	if err == nil || !strings.Contains(err.Error(), "DiagramSpec JSON") {
		t.Fatalf("GenerateSpec() error = %v, want JSON rejection", err)
	}
}

type specGeneratorTestChat struct {
	reply    string
	messages []ports.ChatMessage
}

func (c *specGeneratorTestChat) Generate(_ context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
	c.messages = append([]ports.ChatMessage(nil), messages...)
	return ports.ChatReply{Content: c.reply}, nil
}

func (*specGeneratorTestChat) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent)
	errs := make(chan error)
	close(events)
	close(errs)
	return events, errs
}

func (*specGeneratorTestChat) Tools() []ports.Tool { return nil }
