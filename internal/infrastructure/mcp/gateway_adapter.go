// Package mcp adapts discovered remote MCP tools into DrawPilot's governed
// ToolGateway definitions. It deliberately knows nothing about a particular
// server vendor, so Baidu Search remains a configuration choice.
package mcp

import (
	"context"
	"fmt"
	"strings"

	"drawpilot/internal/domain/tool"
)

type Tool struct {
	Name        string
	Description string
}

type Client interface {
	ListTools(context.Context) ([]Tool, error)
	CallTool(context.Context, string, map[string]any) (map[string]any, error)
}

// DiscoverDefinitions creates a separate stable ID for every allowed remote
// tool: <server-id>.<remote-tool-name>. Tools outside allowedNames are never
// shown to a model or registered with the ToolGateway.
func DiscoverDefinitions(ctx context.Context, client Client, serverID string, allowedNames []string) ([]tool.Definition, error) {
	if client == nil {
		return nil, fmt.Errorf("MCP client is required")
	}
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return nil, fmt.Errorf("MCP server id is required")
	}
	allowed := make(map[string]struct{}, len(allowedNames))
	for _, name := range allowedNames {
		if name = strings.TrimSpace(name); name != "" {
			allowed[name] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("MCP server %q allowed tool names are required", serverID)
	}

	remoteTools, err := client.ListTools(ctx)
	if err != nil {
		return nil, fmt.Errorf("discover MCP server %q tools: %w", serverID, err)
	}
	definitions := make([]tool.Definition, 0, len(remoteTools))
	seen := make(map[string]struct{}, len(remoteTools))
	for _, remote := range remoteTools {
		remoteName := strings.TrimSpace(remote.Name)
		if _, ok := allowed[remoteName]; !ok {
			continue
		}
		if _, duplicate := seen[remoteName]; duplicate {
			return nil, fmt.Errorf("MCP server %q returned duplicate tool %q", serverID, remoteName)
		}
		seen[remoteName] = struct{}{}
		name := remoteName
		definitions = append(definitions, tool.Definition{
			ID:          serverID + "." + name,
			Origin:      "mcp:" + serverID,
			Description: strings.TrimSpace(remote.Description),
			Invoke: func(callCtx context.Context, call tool.Call) (tool.Result, error) {
				result, err := client.CallTool(callCtx, name, call.Arguments)
				if err != nil {
					return tool.Result{}, fmt.Errorf("MCP %s.%s: %w", serverID, name, err)
				}
				return tool.Result{Output: result}, nil
			},
		})
	}
	return definitions, nil
}
