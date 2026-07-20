package adkv2

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	adkmodel "google.golang.org/adk/v2/model"
	"google.golang.org/genai"
)

// PortLLM adapts DrawPilot's OpenAI-compatible ChatModel port to the real
// Google ADK v2 model.LLM interface. ADK retains control of the tool loop;
// this adapter only translates messages, function calls and stream deltas.
type PortLLM struct {
	name string
	chat ports.ChatModel
}

func NewPortLLM(name string, chat ports.ChatModel) *PortLLM {
	return &PortLLM{name: strings.TrimSpace(name), chat: chat}
}

func (m *PortLLM) Name() string { return m.name }

func (m *PortLLM) GenerateContent(ctx context.Context, request *adkmodel.LLMRequest, stream bool) iter.Seq2[*adkmodel.LLMResponse, error] {
	return func(yield func(*adkmodel.LLMResponse, error) bool) {
		if m == nil || m.chat == nil {
			yield(nil, fmt.Errorf("ADK v2 port chat model is required"))
			return
		}
		messages, err := toPortMessages(request)
		if err != nil {
			yield(nil, err)
			return
		}
		if !stream {
			reply, err := m.chat.Generate(ctx, messages)
			if err != nil {
				yield(nil, err)
				return
			}
			response, err := toADKResponse(reply)
			yield(response, err)
			return
		}

		events, errors := m.chat.Stream(ctx, messages)
		var accumulated strings.Builder
		awaitingStreamCompletionAfterToolCall := false
		for events != nil || errors != nil {
			select {
			case <-ctx.Done():
				yield(nil, ctx.Err())
				return
			case event, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				if event.Delta == "" && len(event.ToolCalls) == 0 && !event.Done {
					continue
				}
				if event.Delta != "" {
					accumulated.WriteString(event.Delta)
					if !event.Done {
						response, err := toADKResponse(ports.ChatReply{Content: event.Delta})
						if err != nil {
							yield(nil, err)
							return
						}
						response.Partial = true
						response.TurnComplete = false
						if !yield(response, nil) {
							return
						}
					}
				}
				if len(event.ToolCalls) > 0 {
					response, err := toADKResponse(ports.ChatReply{Content: accumulated.String(), ToolCalls: event.ToolCalls})
					if err != nil {
						yield(nil, err)
						return
					}
					response.Partial = false
					response.TurnComplete = true
					if !yield(response, nil) {
						return
					}
					if event.Done {
						return
					}
					awaitingStreamCompletionAfterToolCall = true
					continue
				}
				if event.Done {
					// OpenAI-compatible providers normally end text generation with
					// an empty `data: [DONE]` event. ADK persists OutputKey values
					// only from the final event, so it must receive the accumulated
					// text rather than that empty transport marker.
					if awaitingStreamCompletionAfterToolCall {
						return
					}
					response, err := toADKResponse(ports.ChatReply{Content: accumulated.String()})
					if err != nil {
						yield(nil, err)
						return
					}
					response.Partial = false
					response.TurnComplete = true
					yield(response, nil)
					return
				}
			case err, ok := <-errors:
				if !ok {
					errors = nil
					continue
				}
				if err != nil {
					yield(nil, err)
					return
				}
			}
		}
	}
}

func toPortMessages(request *adkmodel.LLMRequest) ([]ports.ChatMessage, error) {
	if request == nil {
		return nil, fmt.Errorf("ADK LLM request is required")
	}
	result := make([]ports.ChatMessage, 0, len(request.Contents)+1)
	if request.Config != nil && request.Config.SystemInstruction != nil {
		if text := contentText(request.Config.SystemInstruction); text != "" {
			result = append(result, ports.ChatMessage{Role: ports.ChatRoleSystem, Content: text})
		}
	}
	for _, content := range request.Contents {
		if content == nil {
			continue
		}
		message := ports.ChatMessage{Role: toPortRole(content.Role)}
		var text strings.Builder
		for _, part := range content.Parts {
			if part == nil {
				continue
			}
			text.WriteString(part.Text)
			if part.FunctionCall != nil {
				arguments, err := json.Marshal(part.FunctionCall.Args)
				if err != nil {
					return nil, fmt.Errorf("encode ADK function call %q arguments: %w", part.FunctionCall.Name, err)
				}
				message.ToolCalls = append(message.ToolCalls, ports.ChatToolCall{ID: part.FunctionCall.ID, Name: part.FunctionCall.Name, Arguments: string(arguments)})
			}
			if part.FunctionResponse != nil {
				encoded, err := json.Marshal(part.FunctionResponse.Response)
				if err != nil {
					return nil, fmt.Errorf("encode ADK function response %q: %w", part.FunctionResponse.Name, err)
				}
				result = append(result, ports.ChatMessage{
					Role: ports.ChatRoleTool, Content: string(encoded), ToolCallID: part.FunctionResponse.ID, Name: part.FunctionResponse.Name,
				})
			}
		}
		message.Content = text.String()
		if message.Content != "" || len(message.ToolCalls) > 0 {
			result = append(result, message)
		}
	}
	return result, nil
}

func toPortRole(role string) ports.ChatRole {
	switch role {
	case genai.RoleModel:
		return ports.ChatRoleAssistant
	case genai.RoleUser:
		return ports.ChatRoleUser
	default:
		return ports.ChatRoleUser
	}
}

func toADKResponse(reply ports.ChatReply) (*adkmodel.LLMResponse, error) {
	parts := make([]*genai.Part, 0, len(reply.ToolCalls)+1)
	if reply.Content != "" {
		parts = append(parts, &genai.Part{Text: reply.Content})
	}
	for _, call := range reply.ToolCalls {
		arguments := map[string]any{}
		if raw := strings.TrimSpace(call.Arguments); raw != "" {
			if err := json.Unmarshal([]byte(raw), &arguments); err != nil {
				return nil, fmt.Errorf("decode tool call %q arguments: %w", call.Name, err)
			}
		}
		parts = append(parts, &genai.Part{FunctionCall: &genai.FunctionCall{ID: call.ID, Name: call.Name, Args: arguments}})
	}
	return &adkmodel.LLMResponse{Content: &genai.Content{Role: genai.RoleModel, Parts: parts}, TurnComplete: true}, nil
}
