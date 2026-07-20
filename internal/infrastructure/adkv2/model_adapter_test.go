package adkv2

import (
	"context"
	"testing"

	"drawpilot/internal/domain/agent/ports"
	adkmodel "google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

func TestPortLLMBridgesChatModelAndFunctionCalls(t *testing.T) {
	chat := &fakePortChatModel{reply: ports.ChatReply{
		Content:   "我将调用工具",
		ToolCalls: []ports.ChatToolCall{{ID: "call-1", Name: "diagram.generate", Arguments: `{"spec":{}}`}},
	}}
	llm := NewPortLLM("test-model", chat)

	var response *adkmodel.LLMResponse
	for item, err := range llm.GenerateContent(context.Background(), &adkmodel.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("绘制订单流程", genai.RoleUser)},
	}, false) {
		if err != nil {
			t.Fatalf("GenerateContent() error = %v", err)
		}
		response = item
	}
	if len(chat.messages) != 1 || chat.messages[0].Role != ports.ChatRoleUser || chat.messages[0].Content != "绘制订单流程" {
		t.Fatalf("messages = %#v", chat.messages)
	}
	if response == nil || response.Content == nil || response.Content.Parts[0].Text != "我将调用工具" {
		t.Fatalf("response = %#v", response)
	}
	call := response.Content.Parts[1].FunctionCall
	if call == nil || call.ID != "call-1" || call.Name != "diagram.generate" || call.Args["spec"] == nil {
		t.Fatalf("function call = %#v", call)
	}
}

func TestPortLLMBridgesStreamingDeltas(t *testing.T) {
	chat := &fakePortChatModel{stream: []ports.ChatStreamEvent{{Delta: "绘制"}, {Delta: "完成"}, {Done: true}}}
	llm := NewPortLLM("test-model", chat)
	var partials []string
	var final string
	for response, err := range llm.GenerateContent(context.Background(), &adkmodel.LLMRequest{Contents: []*genai.Content{genai.NewContentFromText("go", genai.RoleUser)}}, true) {
		if err != nil {
			t.Fatalf("GenerateContent() error = %v", err)
		}
		if response != nil && response.Content != nil && len(response.Content.Parts) > 0 {
			if response.Partial {
				partials = append(partials, response.Content.Parts[0].Text)
			} else {
				final = response.Content.Parts[0].Text
			}
		}
	}
	if len(partials) != 2 || partials[0] != "绘制" || partials[1] != "完成" {
		t.Fatalf("partial stream = %#v", partials)
	}
	if final != "绘制完成" {
		t.Fatalf("final stream output = %q, want accumulated text", final)
	}
}

func TestPortLLMEmitsFinalResponseForEmptyStreamCompletion(t *testing.T) {
	chat := &fakePortChatModel{stream: []ports.ChatStreamEvent{{Delta: "绘制中"}, {Done: true}}}
	llm := NewPortLLM("test-model", chat)
	var sawFinal bool
	for response, err := range llm.GenerateContent(context.Background(), &adkmodel.LLMRequest{
		Contents: []*genai.Content{genai.NewContentFromText("go", genai.RoleUser)},
	}, true) {
		if err != nil {
			t.Fatalf("GenerateContent() error = %v", err)
		}
		if response != nil && response.TurnComplete && !response.Partial {
			sawFinal = true
		}
	}
	if !sawFinal {
		t.Fatal("stream completion was dropped; ADK receives only a partial final event")
	}
}

type fakePortChatModel struct {
	reply    ports.ChatReply
	stream   []ports.ChatStreamEvent
	messages []ports.ChatMessage
}

func (m *fakePortChatModel) Generate(_ context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
	m.messages = append([]ports.ChatMessage(nil), messages...)
	return m.reply, nil
}

func (m *fakePortChatModel) Stream(_ context.Context, messages []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	m.messages = append([]ports.ChatMessage(nil), messages...)
	events := make(chan ports.ChatStreamEvent, len(m.stream))
	errs := make(chan error)
	go func() {
		defer close(events)
		defer close(errs)
		for _, event := range m.stream {
			events <- event
		}
	}()
	return events, errs
}

func (*fakePortChatModel) Tools() []ports.Tool { return nil }
