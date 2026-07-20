package ai

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	domaintool "drawpilot/internal/domain/tool"
	"drawpilot/internal/infrastructure/diagram"
)

func TestToolFactoryRegistersGatewayBackedLocalDiagramTool(t *testing.T) {
	router := NewMCPToolRouter()
	factory := NewToolFactory(router)
	gateway := domaintool.NewGateway(diagram.NewLocalToolDefinitions(diagram.NewEngine()))
	factory.UseLocalTools(NewGatewayTools(gateway, "diagram.generate"))

	tools, err := factory.BuildTools(context.Background(), model.ToolMCPConfig{Local: &model.LocalToolParameters{Name: "diagram.generate"}})
	if err != nil {
		t.Fatalf("BuildTools() error = %v", err)
	}
	if len(tools) != 1 || tools[0].Name() != "diagram.generate" {
		t.Fatalf("tools = %#v", tools)
	}

	result, err := router.CallTool(context.Background(), "diagram.generate", `{"spec":{"nodes":[{"id":"api","label":"API","width":120,"height":60}]}}`)
	if err != nil || !strings.Contains(result, "<mxfile") {
		t.Fatalf("CallTool() = %q, %v", result, err)
	}
}

func TestGatewayToolUsesAgentContextIdentityInsteadOfModelArguments(t *testing.T) {
	var received domaintool.Call
	gateway := domaintool.NewGateway([]domaintool.Definition{{
		ID: "knowledge.search",
		Invoke: func(_ context.Context, call domaintool.Call) (domaintool.Result, error) {
			received = call
			return domaintool.Result{Output: map[string]any{"ok": true}}, nil
		},
	}})
	tool := GatewayTool{ToolName: "knowledge.search", Gateway: gateway}
	ctx := gatewayIdentityContext{Context: context.Background(), userID: "user-a", sessionID: "session-a"}

	if _, err := tool.Call(ctx, `{"query":"审批","user_id":"user-b"}`); err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if received.UserID != "user-a" || received.SessionID != "session-a" {
		t.Fatalf("received call=%+v", received)
	}
}

type gatewayIdentityContext struct {
	context.Context
	userID    string
	sessionID string
}

func (c gatewayIdentityContext) UserID() string    { return c.userID }
func (c gatewayIdentityContext) SessionID() string { return c.sessionID }
