package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
)

const workflowPlannerPrompt = `你是 DrawPilot 的受控工作流规划器。
根据用户最新任务，只能输出一个 WorkflowSpec JSON 对象，不要输出 Markdown、解释、工具调用、Draw.io XML 或任何其他字段。
只允许节点 type: sequential、parallel、loop、agent。
agent 节点只能包含 type、id、agent_ref；sequential/parallel 只能包含 type、id、children；loop 只能包含 type、id、max_iterations、body。
禁止 tool、capability、condition、任意代码、MCP 工具和额外字段。
循环 max_iterations 必须为 1 到 3 的整数。示例：
{"root":{"type":"sequential","id":"root","children":[{"type":"agent","id":"analyse","agent_ref":"analyst"},{"type":"agent","id":"draw","agent_ref":"drawer"}]}}`

// WorkflowPlanner translates a natural-language task into a deliberately
// small JSON DSL. Policy enforcement remains in routing.WorkflowSpec so an
// LLM response cannot decide its own agent permissions or resource budget.
type WorkflowPlanner struct {
	chat ports.ChatModel
}

func NewWorkflowPlanner(chat ports.ChatModel) (*WorkflowPlanner, error) {
	if chat == nil {
		return nil, fmt.Errorf("workflow planner chat model is required")
	}
	return &WorkflowPlanner{chat: chat}, nil
}

func (p *WorkflowPlanner) Plan(ctx context.Context, message string) (routing.WorkflowSpec, error) {
	if p == nil || p.chat == nil {
		return routing.WorkflowSpec{}, fmt.Errorf("workflow planner is required")
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return routing.WorkflowSpec{}, fmt.Errorf("workflow planning message is required")
	}
	reply, err := p.chat.Generate(ctx, []ports.ChatMessage{
		{Role: ports.ChatRoleSystem, Content: workflowPlannerPrompt},
		{Role: ports.ChatRoleUser, Content: message},
	})
	if err != nil {
		return routing.WorkflowSpec{}, fmt.Errorf("request dynamic workflow plan: %w", err)
	}
	if len(reply.ToolCalls) > 0 {
		return routing.WorkflowSpec{}, fmt.Errorf("dynamic workflow response must be JSON, not tool calls")
	}
	raw := stripJSONFence(reply.Content)
	if !strings.HasPrefix(raw, "{") {
		return routing.WorkflowSpec{}, fmt.Errorf("dynamic workflow JSON object is required")
	}
	var spec routing.WorkflowSpec
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&spec); err != nil {
		return routing.WorkflowSpec{}, fmt.Errorf("decode dynamic workflow JSON: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return routing.WorkflowSpec{}, err
	}
	return spec, nil
}
