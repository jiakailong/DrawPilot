package diagram

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"drawpilot/internal/domain/tool"
)

// NewLocalToolDefinitions exposes deterministic local capabilities through
// the governed ToolGateway. Models pass DiagramSpec/Patch JSON-shaped values;
// only this adapter asks Engine to render Draw.io XML.
func NewLocalToolDefinitions(engine *Engine) []tool.Definition {
	if engine == nil {
		engine = NewEngine()
	}
	return []tool.Definition{
		{ID: "prompt.optimize", Origin: "local", Description: "Normalize a drawing request", Validate: requireString("request"), Invoke: optimizePrompt},
		{ID: "diagram.generate", Origin: "local", Description: "Render validated DiagramSpec as Draw.io XML", Validate: requireArgument("spec"), Invoke: generateDiagram(engine)},
		{ID: "diagram.apply_patch", Origin: "local", Description: "Apply DiagramPatch and render Draw.io XML", Validate: requireArgument("spec", "patch"), Invoke: applyDiagramPatch(engine)},
		{ID: "diagram.validate", Origin: "local", Description: "Validate DiagramSpec without modifying canvas", Validate: requireArgument("spec"), Invoke: validateDiagram(engine)},
	}
}

func requireArgument(keys ...string) tool.Validator {
	return func(call tool.Call) error {
		for _, key := range keys {
			if _, ok := call.Arguments[key]; !ok {
				return fmt.Errorf("argument %q is required", key)
			}
		}
		return nil
	}
}

func requireString(key string) tool.Validator {
	return func(call tool.Call) error {
		value, ok := call.Arguments[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			return fmt.Errorf("argument %q must be a non-empty string", key)
		}
		return nil
	}
}

func optimizePrompt(_ context.Context, call tool.Call) (tool.Result, error) {
	request := strings.TrimSpace(call.Arguments["request"].(string))
	prompt := "图表需求：" + request + "。请以 DiagramSpec 或 DiagramPatch 表达节点、连线和布局；不要输出 Draw.io XML。"
	return tool.Result{Output: map[string]any{"prompt": prompt}}, nil
}

func generateDiagram(engine *Engine) tool.Invoker {
	return func(_ context.Context, call tool.Call) (tool.Result, error) {
		var spec DiagramSpec
		if err := decodeArgument(call.Arguments["spec"], &spec); err != nil {
			return tool.Result{}, fmt.Errorf("decode DiagramSpec: %w", err)
		}
		rendered, err := engine.RenderXML(spec)
		if err != nil {
			return tool.Result{}, err
		}
		return tool.Result{Output: map[string]any{"spec": spec, "xml": rendered}}, nil
	}
}

func applyDiagramPatch(engine *Engine) tool.Invoker {
	return func(_ context.Context, call tool.Call) (tool.Result, error) {
		var spec DiagramSpec
		if err := decodeArgument(call.Arguments["spec"], &spec); err != nil {
			return tool.Result{}, fmt.Errorf("decode DiagramSpec: %w", err)
		}
		var patch DiagramPatch
		if err := decodeArgument(call.Arguments["patch"], &patch); err != nil {
			return tool.Result{}, fmt.Errorf("decode DiagramPatch: %w", err)
		}
		updated, err := engine.ApplyPatch(spec, patch)
		if err != nil {
			return tool.Result{}, err
		}
		rendered, err := engine.RenderXML(updated)
		if err != nil {
			return tool.Result{}, err
		}
		return tool.Result{Output: map[string]any{"spec": updated, "xml": rendered}}, nil
	}
}

func validateDiagram(engine *Engine) tool.Invoker {
	return func(_ context.Context, call tool.Call) (tool.Result, error) {
		var spec DiagramSpec
		if err := decodeArgument(call.Arguments["spec"], &spec); err != nil {
			return tool.Result{}, fmt.Errorf("decode DiagramSpec: %w", err)
		}
		if err := engine.Validate(spec); err != nil {
			return tool.Result{}, err
		}
		return tool.Result{Output: map[string]any{"valid": true}}, nil
	}
}

func decodeArgument(value any, target any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}
