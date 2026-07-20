package mcp

import (
	"context"
	"encoding/json"
	"fmt"

	legacyai "drawpilot/internal/infrastructure/ai"
)

// SSEClient is a compatibility adapter for the repository's existing MCP SSE
// transport. The interface above lets it be replaced by the official MCP Go
// SDK Streamable HTTP client during the ADK v2 migration without changing the
// ToolGateway contract.
type SSEClient struct {
	client *legacyai.MCPSSEClient
}

func NewSSEClient(baseURI, endpoint string, requestTimeoutMillis int) *SSEClient {
	return &SSEClient{client: legacyai.NewMCPSSEClient(baseURI, endpoint, requestTimeoutMillis)}
}

func (c *SSEClient) ListTools(ctx context.Context) ([]Tool, error) {
	if c == nil || c.client == nil {
		return nil, fmt.Errorf("MCP SSE client is required")
	}
	names, err := c.client.ListTools(ctx)
	if err != nil {
		return nil, err
	}
	tools := make([]Tool, 0, len(names))
	for _, name := range names {
		tools = append(tools, Tool{Name: name})
	}
	return tools, nil
}

func (c *SSEClient) CallTool(ctx context.Context, name string, arguments map[string]any) (map[string]any, error) {
	if c == nil || c.client == nil {
		return nil, fmt.Errorf("MCP SSE client is required")
	}
	raw, err := json.Marshal(arguments)
	if err != nil {
		return nil, fmt.Errorf("encode MCP arguments: %w", err)
	}
	result, err := c.client.CallTool(ctx, name, string(raw))
	if err != nil {
		return nil, err
	}
	return map[string]any{"content": result}, nil
}
