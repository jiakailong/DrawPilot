package mcp

import (
	"context"
	"errors"
	"testing"

	"drawpilot/internal/domain/tool"
)

type fakeClient struct {
	tools    []Tool
	calledAs string
	called   map[string]any
}

func (f *fakeClient) ListTools(context.Context) ([]Tool, error) {
	return append([]Tool(nil), f.tools...), nil
}

func (f *fakeClient) CallTool(_ context.Context, name string, arguments map[string]any) (map[string]any, error) {
	f.calledAs = name
	f.called = arguments
	return map[string]any{"summary": "result"}, nil
}

func TestDiscoverDefinitionsOnlyPublishesAllowedRemoteTools(t *testing.T) {
	client := &fakeClient{tools: []Tool{{Name: "web_search"}, {Name: "admin_delete"}}}
	definitions, err := DiscoverDefinitions(context.Background(), client, "baidu-search", []string{"web_search"})
	if err != nil {
		t.Fatalf("DiscoverDefinitions() error = %v", err)
	}
	if len(definitions) != 1 || definitions[0].ID != "baidu-search.web_search" {
		t.Fatalf("definitions = %#v", definitions)
	}

	gateway := tool.NewGateway(definitions)
	result, err := gateway.Call(context.Background(), tool.Call{
		ToolID:         "baidu-search.web_search",
		IdempotencyKey: "search-1",
		Arguments:      map[string]any{"query": "Draw.io"},
	})
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if client.calledAs != "web_search" || client.called["query"] != "Draw.io" || result.Output["summary"] != "result" {
		t.Fatalf("remote call = %q %#v %#v", client.calledAs, client.called, result)
	}
	_, err = gateway.Call(context.Background(), tool.Call{ToolID: "baidu-search.admin_delete"})
	if !errors.Is(err, tool.ErrToolUnavailable) {
		t.Fatalf("unallowed tool error = %v", err)
	}
}
