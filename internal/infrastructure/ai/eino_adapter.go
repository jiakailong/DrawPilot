package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
)

type EinoProvider struct {
	requestTimeout time.Duration
}

type EinoAPIConfig struct {
	BaseURL         string
	APIKey          string
	CompletionsPath string
	EmbeddingsPath  string
}

type EinoChatModel struct {
	client    *OpenAIClient
	tools     []ports.Tool
	toolNames toolNameCodec
}

type EinoTool struct {
	ToolName string
}

func NewEinoProvider() *EinoProvider {
	return &EinoProvider{requestTimeout: 5 * time.Minute}
}

func (p *EinoProvider) WithRequestTimeout(timeout time.Duration) *EinoProvider {
	if timeout > 0 {
		p.requestTimeout = timeout
	}
	return p
}

func (p *EinoProvider) NewAPI(_ context.Context, config model.AiAPIConfig) (ports.ModelAPI, error) {
	if strings.TrimSpace(config.BaseURL) == "" {
		return nil, fmt.Errorf("base url is required")
	}
	if strings.TrimSpace(config.APIKey) == "" {
		return nil, fmt.Errorf("api key is required")
	}
	return EinoAPIConfig{
		BaseURL:         config.BaseURL,
		APIKey:          config.APIKey,
		CompletionsPath: config.CompletionsPath,
		EmbeddingsPath:  config.EmbeddingsPath,
	}, nil
}

func (p *EinoProvider) NewChatModel(_ context.Context, api ports.ModelAPI, config model.ChatModelConfig, tools []ports.Tool) (ports.ChatModel, error) {
	if api == nil {
		return nil, fmt.Errorf("model api is required")
	}
	if strings.TrimSpace(config.Model) == "" {
		return nil, fmt.Errorf("model is required")
	}
	apiCfg, ok := api.(EinoAPIConfig)
	if !ok {
		return nil, fmt.Errorf("unsupported model api type %T", api)
	}
	completionsURL := joinURL(apiCfg.BaseURL, apiCfg.CompletionsPath)
	timeout := p.requestTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	client := NewOpenAIClient(completionsURL, apiCfg.APIKey, config.Model, timeout)
	return &EinoChatModel{client: client, tools: tools, toolNames: newToolNameCodec(tools)}, nil
}

func (m *EinoChatModel) Tools() []ports.Tool {
	return m.tools
}

func (m *EinoChatModel) Generate(ctx context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
	reply, err := m.client.Generate(ctx, m.toWireMessages(messages), m.toolDefs())
	if err != nil {
		return ports.ChatReply{}, err
	}
	return m.toInternalReply(reply), nil
}

func (m *EinoChatModel) Stream(ctx context.Context, messages []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	rawEvents, rawErrors := m.client.Stream(ctx, m.toWireMessages(messages), m.toolDefs())
	events := make(chan ports.ChatStreamEvent, 8)
	errors := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(errors)
		for rawEvents != nil || rawErrors != nil {
			select {
			case <-ctx.Done():
				errors <- ctx.Err()
				return
			case event, ok := <-rawEvents:
				if !ok {
					rawEvents = nil
					continue
				}
				event.ToolCalls = m.toInternalToolCalls(event.ToolCalls)
				select {
				case events <- event:
				case <-ctx.Done():
					errors <- ctx.Err()
					return
				}
			case err, ok := <-rawErrors:
				if !ok {
					rawErrors = nil
					continue
				}
				if err != nil {
					errors <- err
					return
				}
			}
		}
	}()
	return events, errors
}

func (m *EinoChatModel) toolDefs() []OpenAIToolDef {
	if len(m.tools) == 0 {
		return nil
	}
	defs := make([]OpenAIToolDef, 0, len(m.tools))
	for _, tool := range m.tools {
		desc := ""
		if d, ok := tool.(ports.ToolDescriptor); ok {
			desc = d.Description()
		}
		defs = append(defs, OpenAIToolDef{Name: m.codec().toWire(tool.Name()), Description: desc})
	}
	return defs
}

func (m *EinoChatModel) codec() toolNameCodec {
	if len(m.toolNames.toWireNames) > 0 {
		return m.toolNames
	}
	return newToolNameCodec(m.tools)
}

func (m *EinoChatModel) toWireMessages(messages []ports.ChatMessage) []ports.ChatMessage {
	codec := m.codec()
	result := make([]ports.ChatMessage, len(messages))
	for index, message := range messages {
		result[index] = message
		if message.Role == ports.ChatRoleTool && message.Name != "" {
			result[index].Name = codec.toWire(message.Name)
		}
		result[index].ToolCalls = toWireToolCalls(codec, message.ToolCalls)
	}
	return result
}

func (m *EinoChatModel) toInternalReply(reply ports.ChatReply) ports.ChatReply {
	reply.ToolCalls = m.toInternalToolCalls(reply.ToolCalls)
	return reply
}

func (m *EinoChatModel) toInternalToolCalls(calls []ports.ChatToolCall) []ports.ChatToolCall {
	if len(calls) == 0 {
		return nil
	}
	codec := m.codec()
	result := append([]ports.ChatToolCall(nil), calls...)
	for index := range result {
		result[index].Name = codec.toInternal(result[index].Name)
	}
	return result
}

func toWireToolCalls(codec toolNameCodec, calls []ports.ChatToolCall) []ports.ChatToolCall {
	if len(calls) == 0 {
		return nil
	}
	result := append([]ports.ChatToolCall(nil), calls...)
	for index := range result {
		result[index].Name = codec.toWire(result[index].Name)
	}
	return result
}

// toolNameCodec keeps DrawPilot's expressive internal IDs (for example
// "diagram.generate") out of the stricter OpenAI-compatible function-name
// protocol. The mapping lives at the model boundary and is reversed before
// the ADK/ToolGateway sees a call.
type toolNameCodec struct {
	toWireNames     map[string]string
	toInternalNames map[string]string
}

func newToolNameCodec(tools []ports.Tool) toolNameCodec {
	codec := toolNameCodec{toWireNames: make(map[string]string, len(tools)), toInternalNames: make(map[string]string, len(tools))}
	for _, tool := range tools {
		if tool == nil {
			continue
		}
		internal := strings.TrimSpace(tool.Name())
		if internal == "" {
			continue
		}
		wire := openAIWireToolName(internal)
		for attempt := 0; ; attempt++ {
			existing, exists := codec.toInternalNames[wire]
			if !exists || existing == internal {
				break
			}
			wire = uniqueOpenAIWireToolName(openAIWireToolName(internal), fmt.Sprintf("%s#%d", internal, attempt))
		}
		codec.toWireNames[internal] = wire
		codec.toInternalNames[wire] = internal
	}
	return codec
}

func (c toolNameCodec) toWire(name string) string {
	if mapped, ok := c.toWireNames[name]; ok {
		return mapped
	}
	return name
}

func (c toolNameCodec) toInternal(name string) string {
	if mapped, ok := c.toInternalNames[name]; ok {
		return mapped
	}
	return name
}

func openAIWireToolName(name string) string {
	var builder strings.Builder
	for _, runeValue := range name {
		if (runeValue >= 'a' && runeValue <= 'z') || (runeValue >= 'A' && runeValue <= 'Z') || (runeValue >= '0' && runeValue <= '9') || runeValue == '_' || runeValue == '-' {
			builder.WriteRune(runeValue)
			continue
		}
		builder.WriteByte('_')
	}
	result := strings.Trim(builder.String(), "_")
	if result == "" {
		result = "tool"
	}
	return limitWireToolName(result, name)
}

func uniqueOpenAIWireToolName(base, original string) string {
	sum := sha256.Sum256([]byte(original))
	suffix := "_" + hex.EncodeToString(sum[:])[:10]
	if len(base)+len(suffix) > 64 {
		base = base[:64-len(suffix)]
	}
	return base + suffix
}

func limitWireToolName(name, original string) string {
	if len(name) <= 64 {
		return name
	}
	return uniqueOpenAIWireToolName(name[:53], original)
}

func (t EinoTool) Name() string {
	return t.ToolName
}

func joinURL(base, path string) string {
	base = strings.TrimRight(base, "/")
	path = strings.TrimLeft(path, "/")
	if path == "" {
		return base
	}
	return base + "/" + path
}
