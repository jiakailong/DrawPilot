// Package eino contains structured capability graphs built with CloudWeGo
// Eino. It is deliberately separate from the ADK runtime: Eino transforms
// typed model/tool data, while ADK owns a conversation invocation and hooks.
package eino

import (
	"context"
	"fmt"
	"strings"

	"drawpilot/internal/domain/execution"
	"drawpilot/internal/infrastructure/diagram"
	"github.com/cloudwego/eino/compose"
)

// CapabilityInput is the typed input contract for a diagram-generation
// capability. It intentionally contains no mutable session object.
type CapabilityInput struct {
	Request string
}

// CapabilityOutcome is a validated, renderable result and its proposed state
// patch. A caller must still send Patch through execution.Pipeline and a
// persistence boundary; Eino itself performs no session/database writes.
type CapabilityOutcome struct {
	OptimizedPrompt string
	Spec            diagram.DiagramSpec
	XML             string
	Patch           execution.StatePatch
}

// SpecGenerator is the only model-facing boundary in this graph. A concrete
// DeepSeek/Eino model adapter can implement it, while tests and deterministic
// use cases can supply SpecGeneratorFunc.
type SpecGenerator interface {
	GenerateSpec(context.Context, string) (diagram.DiagramSpec, error)
}

type SpecGeneratorFunc func(context.Context, string) (diagram.DiagramSpec, error)

func (f SpecGeneratorFunc) GenerateSpec(ctx context.Context, prompt string) (diagram.DiagramSpec, error) {
	return f(ctx, prompt)
}

// DiagramCapabilityGraph is a compiled Eino chain:
// normalize request -> obtain structured DiagramSpec -> validate/render ->
// create a context patch proposal.
type DiagramCapabilityGraph struct {
	runnable compose.Runnable[CapabilityInput, CapabilityOutcome]
}

func NewDiagramCapabilityGraph(engine *diagram.Engine, generator SpecGenerator) (*DiagramCapabilityGraph, error) {
	if engine == nil {
		return nil, fmt.Errorf("diagram engine is required")
	}
	if generator == nil {
		return nil, fmt.Errorf("DiagramSpec generator is required")
	}

	chain := compose.NewChain[CapabilityInput, CapabilityOutcome]()
	chain.AppendLambda(compose.InvokableLambda(normalizeRequest))
	chain.AppendLambda(compose.InvokableLambda(func(ctx context.Context, input normalizedRequest) (generatedSpec, error) {
		spec, err := generator.GenerateSpec(ctx, input.prompt)
		if err != nil {
			return generatedSpec{}, fmt.Errorf("generate DiagramSpec: %w", err)
		}
		return generatedSpec{prompt: input.prompt, spec: spec}, nil
	}))
	chain.AppendLambda(compose.InvokableLambda(func(_ context.Context, input generatedSpec) (CapabilityOutcome, error) {
		if err := engine.Validate(input.spec); err != nil {
			return CapabilityOutcome{}, fmt.Errorf("diagram validation: %w", err)
		}
		xml, err := engine.RenderXML(input.spec)
		if err != nil {
			return CapabilityOutcome{}, fmt.Errorf("render draw.io XML: %w", err)
		}
		return CapabilityOutcome{
			OptimizedPrompt: input.prompt,
			Spec:            input.spec,
			XML:             xml,
			Patch: execution.StatePatch{
				Namespace: execution.NamespaceCanonical,
				Values: map[string]any{
					"optimized_prompt": input.prompt,
					"diagram_spec":     input.spec,
					"drawio_xml":       xml,
				},
			},
		}, nil
	}))

	runnable, err := chain.Compile(context.Background())
	if err != nil {
		return nil, fmt.Errorf("compile Eino diagram capability graph: %w", err)
	}
	return &DiagramCapabilityGraph{runnable: runnable}, nil
}

func (g *DiagramCapabilityGraph) Invoke(ctx context.Context, input CapabilityInput) (CapabilityOutcome, error) {
	if g == nil || g.runnable == nil {
		return CapabilityOutcome{}, fmt.Errorf("Eino diagram capability graph is required")
	}
	return g.runnable.Invoke(ctx, input)
}

// GenerateDiagramSpec lets the compiled Eino graph satisfy ReAct's narrow
// structured-generation contract. ReAct still owns intent routing and canvas
// patching; Eino owns prompt normalization, schema generation and validation.
func (g *DiagramCapabilityGraph) GenerateDiagramSpec(ctx context.Context, request string) (diagram.DiagramSpec, error) {
	outcome, err := g.Invoke(ctx, CapabilityInput{Request: request})
	if err != nil {
		return diagram.DiagramSpec{}, err
	}
	return outcome.Spec, nil
}

type normalizedRequest struct {
	prompt string
}

type generatedSpec struct {
	prompt string
	spec   diagram.DiagramSpec
}

func normalizeRequest(_ context.Context, input CapabilityInput) (normalizedRequest, error) {
	request := strings.TrimSpace(input.Request)
	if request == "" {
		return normalizedRequest{}, fmt.Errorf("diagram request is required")
	}
	return normalizedRequest{prompt: "图表需求：" + request + "。请仅生成结构化 DiagramSpec，包含节点、连线与布局；不要生成 Draw.io XML。"}, nil
}
