package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"drawpilot/internal/domain/agent/ports"
)

func TestEinoChatModelUsesWireSafeToolNamesAndRestoresInternalNames(t *testing.T) {
	var request struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
		Messages []struct {
			Name      string `json:"name"`
			ToolCalls []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{
				"tool_calls": []map[string]any{{
					"id": "call-1", "type": "function",
					"function": map[string]any{"name": "diagram_generate", "arguments": `{"spec":{}}`},
				}},
			}}},
		})
	}))
	defer server.Close()

	tools := []ports.Tool{EinoTool{ToolName: "diagram.generate"}}
	model := &EinoChatModel{
		client:    NewOpenAIClient(server.URL, "key", "model", 0),
		tools:     tools,
		toolNames: newToolNameCodec(tools),
	}
	reply, err := model.Generate(context.Background(), []ports.ChatMessage{
		{Role: ports.ChatRoleAssistant, ToolCalls: []ports.ChatToolCall{{ID: "previous", Name: "diagram.generate", Arguments: `{}`}}},
		{Role: ports.ChatRoleTool, ToolCallID: "previous", Name: "diagram.generate", Content: `{}`},
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if len(request.Tools) != 1 || request.Tools[0].Function.Name != "diagram_generate" {
		t.Fatalf("wire tool definitions = %#v", request.Tools)
	}
	if request.Messages[0].ToolCalls[0].Function.Name != "diagram_generate" || request.Messages[1].Name != "diagram_generate" {
		t.Fatalf("wire messages = %#v", request.Messages)
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Name != "diagram.generate" {
		t.Fatalf("internal reply calls = %#v", reply.ToolCalls)
	}
}

func TestToolNameCodecSeparatesCollidingInternalNames(t *testing.T) {
	tools := []ports.Tool{EinoTool{ToolName: "diagram.generate"}, EinoTool{ToolName: "diagram_generate"}}
	codec := newToolNameCodec(tools)
	if codec.toWire("diagram.generate") == codec.toWire("diagram_generate") {
		t.Fatalf("wire names collide: %#v", codec)
	}
	if codec.toInternal(codec.toWire("diagram.generate")) != "diagram.generate" {
		t.Fatalf("codec did not round-trip dotted tool name")
	}
}

func TestEinoChatModelStreamRestoresInternalToolNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"function\":{\"name\":\"diagram_generate\",\"arguments\":\"{}\"}}]}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()

	tools := []ports.Tool{EinoTool{ToolName: "diagram.generate"}}
	model := &EinoChatModel{
		client:    NewOpenAIClient(server.URL, "key", "model", 0),
		tools:     tools,
		toolNames: newToolNameCodec(tools),
	}
	events, errors := model.Stream(context.Background(), []ports.ChatMessage{{Role: ports.ChatRoleUser, Content: "draw"}})
	var calls []ports.ChatToolCall
	for events != nil || errors != nil {
		select {
		case event, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			calls = append(calls, event.ToolCalls...)
		case err, ok := <-errors:
			if !ok {
				errors = nil
				continue
			}
			if err != nil {
				t.Fatalf("Stream() error = %v", err)
			}
		}
	}
	if len(calls) != 1 || calls[0].Name != "diagram.generate" {
		t.Fatalf("internal streamed calls = %#v", calls)
	}
}
