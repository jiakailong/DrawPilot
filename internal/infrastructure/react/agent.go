// Package react implements DrawPilot's lightweight ReAct drawing agent.
// Reasoning is represented as an explicit intent/route trace; actions are
// deterministic DiagramIR operations rather than unsafe model-produced XML.
package react

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"drawpilot/internal/domain/execution"
	"drawpilot/internal/infrastructure/diagram"
)

type Intent string

const (
	IntentAddNode        Intent = "add_node"
	IntentRemoveNode     Intent = "remove_node"
	IntentAdjustEdge     Intent = "adjust_edge"
	IntentModifyStyle    Intent = "modify_style"
	IntentTemplateSearch Intent = "template_search"
	IntentGenerate       Intent = "generate"
)

type Request struct {
	Message   string
	Arguments map[string]any
	Canvas    *diagram.DiagramSpec
}

type Plan struct {
	Intent    Intent
	Thought   string
	Arguments map[string]any
}

type Planner interface {
	Plan(context.Context, Request) (Plan, error)
}

// DiagramGenerator turns a natural-language drawing request into the typed
// DiagramSpec consumed by the deterministic Diagram Engine. It intentionally
// exposes no raw XML or arbitrary tool-execution capability.
type DiagramGenerator interface {
	GenerateDiagramSpec(context.Context, string) (diagram.DiagramSpec, error)
}

// KeywordPlanner is the deterministic fall-back intent recognizer. A model
// planner may implement Planner and fill the same structured arguments.
type KeywordPlanner struct{}

func (KeywordPlanner) Plan(_ context.Context, request Request) (Plan, error) {
	message := strings.TrimSpace(request.Message)
	if message == "" {
		return Plan{}, fmt.Errorf("drawing request is required")
	}
	lower := strings.ToLower(message)
	intent := IntentGenerate
	switch {
	case containsAny(lower, "模板", "template"):
		intent = IntentTemplateSearch
	case containsAny(lower, "删除", "移除", "remove", "delete"):
		intent = IntentRemoveNode
	case containsAny(lower, "样式", "颜色", "style", "color"):
		intent = IntentModifyStyle
	case containsAny(lower, "连线", "边", "edge", "connect"):
		intent = IntentAdjustEdge
	case containsAny(lower, "添加", "新增", "增加", "add", "insert"):
		intent = IntentAddNode
	}
	return Plan{
		Intent:    intent,
		Thought:   "识别到绘图意图 " + string(intent) + "，选择受治理的本地画布工具执行。",
		Arguments: cloneArguments(request.Arguments),
	}, nil
}

type Template struct {
	ID       string
	Name     string
	Keywords []string
}

type TraceStep struct {
	Thought     string
	Action      string
	Observation string
}

type Result struct {
	Intent    Intent
	Spec      diagram.DiagramSpec
	XML       string
	Templates []Template
	Trace     []TraceStep
	Mutated   bool
}

type Agent struct {
	engine     *diagram.Engine
	planner    Planner
	generator  DiagramGenerator
	templates  []Template
	inputChain execution.Pipeline
	patchChain execution.Pipeline
}

func NewAgent(engine *diagram.Engine, templates []Template) (*Agent, error) {
	if engine == nil {
		return nil, fmt.Errorf("diagram engine is required")
	}
	return &Agent{
		engine:     engine,
		planner:    KeywordPlanner{},
		templates:  cloneTemplates(templates),
		inputChain: execution.NewPipeline(execution.SessionSnapshotHandler{}, execution.InputContractHandler{Required: []string{"message"}}),
		patchChain: execution.NewPipeline(execution.StatePatchHandler{}),
	}, nil
}

// WithPlanner replaces the fall-back recognizer with a structured model
// planner. It returns the receiver to keep bootstrap wiring compact.
func (a *Agent) WithPlanner(planner Planner) *Agent {
	if planner != nil {
		a.planner = planner
	}
	return a
}

// WithGenerator enables natural-language generation. Callers can omit it
// only when they always supply Request.Arguments["spec"] themselves.
func (a *Agent) WithGenerator(generator DiagramGenerator) *Agent {
	if generator != nil {
		a.generator = generator
	}
	return a
}

// Run performs one ReAct turn: reason/route -> local action -> observation.
// The output becomes a StatePatch proposal that is validated by the
// responsibility chain but never persisted directly here.
func (a *Agent) Run(ctx context.Context, envelope *execution.Envelope, request Request) (Result, error) {
	if a == nil || a.engine == nil || a.planner == nil {
		return Result{}, fmt.Errorf("ReAct drawing agent is required")
	}
	if envelope == nil {
		return Result{}, fmt.Errorf("execution envelope is required")
	}
	if err := a.inputChain.Run(ctx, envelope); err != nil {
		return Result{}, err
	}
	canvas, err := resolveCanvas(envelope, request.Canvas)
	if err != nil {
		return Result{}, err
	}
	// A structured planner needs the current DiagramSpec to resolve target
	// node IDs for natural-language edits. The snapshot remains immutable and
	// the planner receives only a copy through Request.Canvas.
	if request.Canvas == nil {
		plannerCanvas := cloneSpec(canvas)
		request.Canvas = &plannerCanvas
	}
	plan, err := a.planner.Plan(ctx, request)
	if err != nil {
		return Result{}, fmt.Errorf("ReAct reason: %w", err)
	}

	result, action, observation, err := a.act(ctx, plan, canvas, request.Message)
	if err != nil {
		return Result{}, fmt.Errorf("ReAct action %q: %w", plan.Intent, err)
	}
	result.Intent = plan.Intent
	result.Trace = []TraceStep{{Thought: plan.Thought, Action: action, Observation: observation}}

	patch := resultPatch(envelope, result, action, observation)
	if err := envelope.Propose(patch); err != nil {
		return Result{}, err
	}
	if err := a.patchChain.Run(ctx, envelope); err != nil {
		return Result{}, err
	}
	return result, nil
}

func (a *Agent) act(ctx context.Context, plan Plan, canvas diagram.DiagramSpec, requestMessage string) (Result, string, string, error) {
	switch plan.Intent {
	case IntentAddNode:
		var nodes []diagram.Node
		if err := decode(plan.Arguments["nodes"], &nodes); err != nil {
			return Result{}, "canvas.add_nodes", "", fmt.Errorf("decode nodes: %w", err)
		}
		updated, err := a.engine.ApplyPatch(canvas, diagram.DiagramPatch{AddNodes: nodes})
		return a.mutated(updated, "canvas.add_nodes", fmt.Sprintf("已新增 %d 个节点", len(nodes)), err)
	case IntentRemoveNode:
		var ids []string
		if err := decode(plan.Arguments["node_ids"], &ids); err != nil {
			return Result{}, "canvas.remove_nodes", "", fmt.Errorf("decode node_ids: %w", err)
		}
		updated, err := a.engine.ApplyPatch(canvas, diagram.DiagramPatch{RemoveNodeIDs: ids})
		return a.mutated(updated, "canvas.remove_nodes", fmt.Sprintf("已删除 %d 个节点", len(ids)), err)
	case IntentAdjustEdge:
		var edges []diagram.Edge
		if err := decode(plan.Arguments["edges"], &edges); err != nil {
			return Result{}, "canvas.adjust_edges", "", fmt.Errorf("decode edges: %w", err)
		}
		updated, err := a.engine.ApplyPatch(canvas, diagram.DiagramPatch{UpdateEdges: edges})
		return a.mutated(updated, "canvas.adjust_edges", fmt.Sprintf("已调整 %d 条连线", len(edges)), err)
	case IntentModifyStyle:
		var nodes []diagram.Node
		if err := decode(plan.Arguments["nodes"], &nodes); err != nil {
			return Result{}, "canvas.modify_style", "", fmt.Errorf("decode nodes: %w", err)
		}
		updated, err := a.engine.ApplyPatch(canvas, diagram.DiagramPatch{UpdateNodes: nodes})
		return a.mutated(updated, "canvas.modify_style", fmt.Sprintf("已修改 %d 个节点样式", len(nodes)), err)
	case IntentTemplateSearch:
		matches := a.searchTemplates(plan.Arguments, canvas)
		return Result{Spec: canvas, Templates: matches}, "template.search", fmt.Sprintf("找到 %d 个模板", len(matches)), nil
	case IntentGenerate:
		var spec diagram.DiagramSpec
		if rawSpec, ok := plan.Arguments["spec"]; ok && rawSpec != nil {
			if err := decode(rawSpec, &spec); err != nil {
				return Result{}, "diagram.generate", "", fmt.Errorf("decode spec: %w", err)
			}
		} else {
			if a.generator == nil {
				return Result{}, "diagram.generate", "", fmt.Errorf("structured DiagramSpec is required when no diagram generator is configured")
			}
			generated, err := a.generator.GenerateDiagramSpec(ctx, requestMessage)
			if err != nil {
				return Result{}, "diagram.generate", "", fmt.Errorf("generate DiagramSpec: %w", err)
			}
			spec = generated
		}
		return a.mutated(spec, "diagram.generate", "已生成新的 DiagramSpec", nil)
	default:
		return Result{}, "", "", fmt.Errorf("unsupported drawing intent %q", plan.Intent)
	}
}

func (a *Agent) mutated(spec diagram.DiagramSpec, action, observation string, actionErr error) (Result, string, string, error) {
	if actionErr != nil {
		return Result{}, action, "", actionErr
	}
	xml, err := a.engine.RenderXML(spec)
	if err != nil {
		return Result{}, action, "", err
	}
	return Result{Spec: spec, XML: xml, Mutated: true}, action, observation, nil
}

func (a *Agent) searchTemplates(arguments map[string]any, canvas diagram.DiagramSpec) []Template {
	query := ""
	if raw, ok := arguments["query"].(string); ok {
		query = raw
	}
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return cloneTemplates(a.templates)
	}
	matches := make([]Template, 0, len(a.templates))
	for _, template := range a.templates {
		if strings.Contains(strings.ToLower(template.Name), query) || containsKeyword(template.Keywords, query) {
			matches = append(matches, cloneTemplate(template))
		}
	}
	return matches
}

func resultPatch(envelope *execution.Envelope, result Result, action, observation string) execution.StatePatch {
	values := map[string]any{
		"react_last_intent":      string(result.Intent),
		"react_last_action":      action,
		"react_last_observation": observation,
	}
	if result.Mutated {
		values["diagram_spec"] = result.Spec
		values["drawio_xml"] = result.XML
		values["canvas_revision"] = envelopeSnapshotRevision(envelope) + 1
	}
	if len(result.Templates) > 0 {
		values["template_matches"] = result.Templates
	}
	return execution.StatePatch{Namespace: execution.NamespaceCanonical, Values: values}
}

func envelopeSnapshotRevision(envelope *execution.Envelope) uint64 {
	// Canvas revision is intentionally read from the immutable snapshot. The
	// persistence adapter will later enforce optimistic locking when applying
	// this proposed increment.
	return envelope.CanvasRevision()
}

func resolveCanvas(envelope *execution.Envelope, requested *diagram.DiagramSpec) (diagram.DiagramSpec, error) {
	if requested != nil {
		return cloneSpec(*requested), nil
	}
	if stored, ok := envelope.StateValue("diagram_spec"); ok && stored != nil {
		var spec diagram.DiagramSpec
		if err := decode(stored, &spec); err != nil {
			return diagram.DiagramSpec{}, fmt.Errorf("decode diagram_spec from session snapshot: %w", err)
		}
		return spec, nil
	}
	return diagram.DiagramSpec{}, nil
}

func decode(value any, target any) error {
	if value == nil {
		return fmt.Errorf("required structured arguments are missing")
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func cloneSpec(spec diagram.DiagramSpec) diagram.DiagramSpec {
	return diagram.DiagramSpec{Name: spec.Name, Nodes: append([]diagram.Node(nil), spec.Nodes...), Edges: append([]diagram.Edge(nil), spec.Edges...)}
}

func cloneArguments(arguments map[string]any) map[string]any {
	if len(arguments) == 0 {
		return map[string]any{}
	}
	result := make(map[string]any, len(arguments))
	for key, value := range arguments {
		result[key] = value
	}
	return result
}

func containsAny(value string, keywords ...string) bool {
	for _, keyword := range keywords {
		if strings.Contains(value, keyword) {
			return true
		}
	}
	return false
}

func containsKeyword(keywords []string, query string) bool {
	for _, keyword := range keywords {
		if strings.Contains(query, strings.ToLower(keyword)) || strings.Contains(strings.ToLower(keyword), query) {
			return true
		}
	}
	return false
}

func cloneTemplate(template Template) Template {
	return Template{ID: template.ID, Name: template.Name, Keywords: append([]string(nil), template.Keywords...)}
}

func cloneTemplates(templates []Template) []Template {
	result := make([]Template, len(templates))
	for index, template := range templates {
		result[index] = cloneTemplate(template)
	}
	return result
}
