package diagram

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/tool"
)

func TestLocalToolDefinitionsGenerateValidatedXMLFromDiagramSpec(t *testing.T) {
	gateway := tool.NewGateway(NewLocalToolDefinitions(NewEngine()))
	result, err := gateway.Call(context.Background(), tool.Call{
		ToolID: "diagram.generate",
		Arguments: map[string]any{
			"spec": map[string]any{
				"name":  "service",
				"nodes": []any{map[string]any{"id": "api", "label": "API", "width": 120, "height": 60}},
			},
		},
	})
	if err != nil {
		t.Fatalf("diagram.generate error = %v", err)
	}
	xml, ok := result.Output["xml"].(string)
	if !ok || !strings.Contains(xml, "<mxfile") || !strings.Contains(xml, "API") {
		t.Fatalf("diagram.generate output = %#v", result.Output)
	}
}
