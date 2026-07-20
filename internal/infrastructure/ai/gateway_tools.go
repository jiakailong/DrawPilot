package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	domaintool "drawpilot/internal/domain/tool"
)

// GatewayTool adapts one governed domain ToolGateway definition to the legacy
// runner's string-based ToolRouter while preserving JSON arguments/results.
type GatewayTool struct {
	ToolName string
	Gateway  *domaintool.Gateway
}

func NewGatewayTools(gateway *domaintool.Gateway, names ...string) []ports.Tool {
	tools := make([]ports.Tool, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			tools = append(tools, GatewayTool{ToolName: name, Gateway: gateway})
		}
	}
	return tools
}

func (t GatewayTool) Name() string { return t.ToolName }

func (t GatewayTool) Call(ctx context.Context, arguments string) (string, error) {
	if t.Gateway == nil {
		return "", fmt.Errorf("local tool %q gateway is unavailable", t.ToolName)
	}
	values := map[string]any{}
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &values); err != nil {
			return "", fmt.Errorf("local tool %q arguments must be JSON: %w", t.ToolName, err)
		}
	}
	call := domaintool.Call{ToolID: t.ToolName, Arguments: values}
	// Google ADK v2's tool context embeds context.Context and exposes the
	// authenticated invocation principal. Keep this structural to preserve the
	// legacy runner bridge while preventing a model JSON argument from becoming
	// a trusted user/session identity.
	if identity, ok := ctx.(interface {
		UserID() string
		SessionID() string
	}); ok {
		call.UserID = strings.TrimSpace(identity.UserID())
		call.SessionID = strings.TrimSpace(identity.SessionID())
	}
	result, err := t.Gateway.Call(ctx, call)
	if err != nil {
		return "", err
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(result.Output); err != nil {
		return "", fmt.Errorf("encode local tool %q result: %w", t.ToolName, err)
	}
	raw := bytes.TrimSpace(encoded.Bytes())
	return string(raw), nil
}
