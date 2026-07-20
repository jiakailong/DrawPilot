package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/infrastructure/diagram"
)

const diagramSpecSystemPrompt = `你是 DrawPilot 的结构化绘图规划器。
把用户的图表需求转换为一个 DiagramSpec JSON 对象，且只能输出 JSON，不能输出 Markdown、解释或 draw.io XML。
JSON 字段为 name、nodes、edges；每个 node 必须包含 id、label、x、y、width、height，每个 edge 必须包含 id、source、target、label。节点尺寸必须为正数，边的 source/target 必须指向已有节点。`

// ChatSpecGenerator constrains a model-facing boundary to a DiagramSpec JSON
// contract. XML is deliberately never accepted here: only Diagram Engine may
// render draw.io XML after the Eino graph validates the decoded structure.
type ChatSpecGenerator struct {
	chat ports.ChatModel
}

func NewChatSpecGenerator(chat ports.ChatModel) (*ChatSpecGenerator, error) {
	if chat == nil {
		return nil, fmt.Errorf("chat model is required")
	}
	return &ChatSpecGenerator{chat: chat}, nil
}

func (g *ChatSpecGenerator) GenerateSpec(ctx context.Context, prompt string) (diagram.DiagramSpec, error) {
	if g == nil || g.chat == nil {
		return diagram.DiagramSpec{}, fmt.Errorf("DiagramSpec chat generator is required")
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return diagram.DiagramSpec{}, fmt.Errorf("DiagramSpec prompt is required")
	}
	reply, err := g.chat.Generate(ctx, []ports.ChatMessage{
		{Role: ports.ChatRoleSystem, Content: diagramSpecSystemPrompt},
		{Role: ports.ChatRoleUser, Content: prompt},
	})
	if err != nil {
		return diagram.DiagramSpec{}, fmt.Errorf("request DiagramSpec from model: %w", err)
	}
	if len(reply.ToolCalls) > 0 {
		return diagram.DiagramSpec{}, fmt.Errorf("DiagramSpec model response must be JSON, not tool calls")
	}
	raw := stripJSONFence(reply.Content)
	if !strings.HasPrefix(raw, "{") {
		return diagram.DiagramSpec{}, fmt.Errorf("DiagramSpec JSON object is required")
	}
	var spec diagram.DiagramSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return diagram.DiagramSpec{}, fmt.Errorf("decode DiagramSpec JSON: %w", err)
	}
	return spec, nil
}

func stripJSONFence(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "```") {
		return raw
	}
	firstNewline := strings.IndexByte(raw, '\n')
	if firstNewline < 0 {
		return raw
	}
	raw = strings.TrimSpace(raw[firstNewline+1:])
	if strings.HasSuffix(raw, "```") {
		raw = strings.TrimSpace(strings.TrimSuffix(raw, "```"))
	}
	return raw
}
