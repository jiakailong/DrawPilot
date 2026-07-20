package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
)

const workflowRouteClassifierPrompt = `你是 DrawPilot 的任务路由分类器。
仅根据用户最新任务，在以下 intent 中选择一个：canvas_edit、simple_generate、complex_generate、research_generate。
只输出一个 JSON 对象，不要输出 Markdown、解释、工具调用或其他字段：
{"intent":"simple_generate","confidence":0.0}
confidence 必须是 0 到 1 之间的数字。`

// WorkflowRouteClassifier is an advisory Eino boundary. Its JSON result is
// still checked by the domain Selector and can only target configured routes.
type WorkflowRouteClassifier struct {
	chat ports.ChatModel
}

func NewWorkflowRouteClassifier(chat ports.ChatModel) (*WorkflowRouteClassifier, error) {
	if chat == nil {
		return nil, fmt.Errorf("workflow route chat model is required")
	}
	return &WorkflowRouteClassifier{chat: chat}, nil
}

func (c *WorkflowRouteClassifier) Classify(ctx context.Context, message string) (routing.Assessment, error) {
	if c == nil || c.chat == nil {
		return routing.Assessment{}, fmt.Errorf("workflow route classifier is required")
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return routing.Assessment{}, fmt.Errorf("workflow route message is required")
	}
	reply, err := c.chat.Generate(ctx, []ports.ChatMessage{
		{Role: ports.ChatRoleSystem, Content: workflowRouteClassifierPrompt},
		{Role: ports.ChatRoleUser, Content: message},
	})
	if err != nil {
		return routing.Assessment{}, fmt.Errorf("request workflow route classification: %w", err)
	}
	if len(reply.ToolCalls) > 0 {
		return routing.Assessment{}, fmt.Errorf("workflow route response must be JSON, not tool calls")
	}
	var response struct {
		Intent     string  `json:"intent"`
		Confidence float64 `json:"confidence"`
	}
	raw := stripJSONFence(reply.Content)
	if !strings.HasPrefix(raw, "{") {
		return routing.Assessment{}, fmt.Errorf("workflow route JSON object is required")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		return routing.Assessment{}, fmt.Errorf("decode workflow route JSON: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return routing.Assessment{}, err
	}
	intent, err := parseRouteIntent(response.Intent)
	if err != nil {
		return routing.Assessment{}, err
	}
	if math.IsNaN(response.Confidence) || math.IsInf(response.Confidence, 0) || response.Confidence < 0 || response.Confidence > 1 {
		return routing.Assessment{}, fmt.Errorf("workflow route confidence must be between 0 and 1")
	}
	return routing.Assessment{Intent: intent, Confidence: response.Confidence, Source: "llm"}, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("workflow route JSON must contain one object")
		}
		return fmt.Errorf("decode trailing workflow route JSON: %w", err)
	}
	return nil
}

func parseRouteIntent(raw string) (routing.Intent, error) {
	intent := routing.Intent(strings.TrimSpace(raw))
	switch intent {
	case routing.IntentCanvasEdit, routing.IntentSimpleGenerate, routing.IntentComplexGenerate, routing.IntentResearchGenerate:
		return intent, nil
	default:
		return "", fmt.Errorf("unsupported intent %q", raw)
	}
}
