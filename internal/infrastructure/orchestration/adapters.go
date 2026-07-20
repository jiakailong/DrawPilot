// Package orchestration binds the framework-neutral Plan-Execute-Replan
// domain loop to DrawPilot's model planner, Eino capability graph and
// deterministic DiagramSpec quality gate.
package orchestration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	domain "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/infrastructure/diagram"
	"drawpilot/internal/infrastructure/eino"
)

const planSystemPrompt = `你是 DrawPilot 的绘图规划智能体。把任务转换为 JSON 对象，字段仅限 goal、steps、payload。
steps 必须是需求分析、绘图执行、质量审查等可执行步骤；payload 中必须有 diagram_request，内容为供绘图执行智能体使用的完整自然语言需求。只输出 JSON。`

// ChatPlanner gives the Plan/Replan stages a strict, inspectable model
// boundary. Version allocation remains deterministic in Go, never delegated
// to a model response.
type ChatPlanner struct{ chat ports.ChatModel }

func NewChatPlanner(chat ports.ChatModel) (*ChatPlanner, error) {
	if chat == nil {
		return nil, fmt.Errorf("planning chat model is required")
	}
	return &ChatPlanner{chat: chat}, nil
}

func (p *ChatPlanner) Analyze(ctx context.Context, request domain.Request) (domain.Plan, error) {
	if p == nil || p.chat == nil {
		return domain.Plan{}, fmt.Errorf("planning chat model is required")
	}
	reply, err := p.chat.Generate(ctx, []ports.ChatMessage{
		{Role: ports.ChatRoleSystem, Content: planSystemPrompt},
		{Role: ports.ChatRoleUser, Content: "任务：" + request.Task + "\n上下文：" + encodeJSON(request.Context)},
	})
	if err != nil {
		return domain.Plan{}, fmt.Errorf("request drawing plan: %w", err)
	}
	plan, err := decodePlan(reply)
	if err != nil {
		return domain.Plan{}, err
	}
	plan.Version = 1
	if strings.TrimSpace(plan.Goal) == "" {
		plan.Goal = request.Task
	}
	if plan.Payload == nil {
		plan.Payload = map[string]any{}
	}
	if strings.TrimSpace(stringValue(plan.Payload["diagram_request"])) == "" {
		plan.Payload["diagram_request"] = request.Task
	}
	if len(plan.Steps) == 0 {
		plan.Steps = []string{"需求分析", "绘图执行", "质量审查"}
	}
	return plan, nil
}

func (p *ChatPlanner) Replan(ctx context.Context, previous domain.Plan, quality domain.QualityReport) (domain.Plan, error) {
	if p == nil || p.chat == nil {
		return domain.Plan{}, fmt.Errorf("planning chat model is required")
	}
	reply, err := p.chat.Generate(ctx, []ports.ChatMessage{
		{Role: ports.ChatRoleSystem, Content: planSystemPrompt},
		{Role: ports.ChatRoleUser, Content: "请依据质量反馈重新规划。原计划：" + encodeJSON(previous) + "\n质量反馈：" + encodeJSON(quality)},
	})
	if err != nil {
		return domain.Plan{}, fmt.Errorf("request drawing replan: %w", err)
	}
	plan, err := decodePlan(reply)
	if err != nil {
		return domain.Plan{}, err
	}
	plan.Version = previous.Version + 1
	if strings.TrimSpace(plan.Goal) == "" {
		plan.Goal = previous.Goal
	}
	if len(plan.Steps) == 0 {
		plan.Steps = append([]string(nil), previous.Steps...)
	}
	if plan.Payload == nil {
		plan.Payload = map[string]any{}
	}
	if strings.TrimSpace(stringValue(plan.Payload["diagram_request"])) == "" {
		plan.Payload["diagram_request"] = stringValue(previous.Payload["diagram_request"])
	}
	plan.Payload["quality_feedback"] = quality.Feedback
	return plan, nil
}

// EinoExecutor executes only the typed DiagramSpec capability graph. It does
// not directly mutate session state; the application service commits its
// accepted artifact through execution.StatePatch after quality approval.
type EinoExecutor struct{ graph *eino.DiagramCapabilityGraph }

func NewEinoExecutor(graph *eino.DiagramCapabilityGraph) (*EinoExecutor, error) {
	if graph == nil {
		return nil, fmt.Errorf("Eino diagram capability graph is required")
	}
	return &EinoExecutor{graph: graph}, nil
}

func (e *EinoExecutor) Execute(ctx context.Context, plan domain.Plan) (domain.ExecutionResult, error) {
	if e == nil || e.graph == nil {
		return domain.ExecutionResult{}, fmt.Errorf("Eino diagram executor is required")
	}
	request := stringValue(plan.Payload["diagram_request"])
	if strings.TrimSpace(request) == "" {
		request = plan.Goal
	}
	outcome, err := e.graph.Invoke(ctx, eino.CapabilityInput{Request: request})
	if err != nil {
		return domain.ExecutionResult{}, err
	}
	return domain.ExecutionResult{Artifact: map[string]any{
		"optimized_prompt": outcome.OptimizedPrompt,
		"diagram_spec":     outcome.Spec,
		"drawio_xml":       outcome.XML,
	}}, nil
}

// DiagramReviewer is the quality-review agent's deterministic gate. It
// verifies the same schema and renderability used in production, preventing a
// model from self-certifying malformed XML or dangling edges.
type DiagramReviewer struct{ engine *diagram.Engine }

func NewDiagramReviewer(engine *diagram.Engine) (*DiagramReviewer, error) {
	if engine == nil {
		return nil, fmt.Errorf("diagram engine is required")
	}
	return &DiagramReviewer{engine: engine}, nil
}

func (r *DiagramReviewer) Review(_ context.Context, _ domain.Plan, result domain.ExecutionResult) (domain.QualityReport, error) {
	if r == nil || r.engine == nil {
		return domain.QualityReport{}, fmt.Errorf("diagram reviewer is required")
	}
	spec, err := decodeArtifactSpec(result.Artifact["diagram_spec"])
	if err != nil {
		return domain.QualityReport{Accepted: false, Feedback: "缺少可审查的 DiagramSpec", Findings: []string{err.Error()}}, nil
	}
	if err := r.engine.Validate(spec); err != nil {
		return domain.QualityReport{Accepted: false, Feedback: "DiagramSpec 校验失败", Findings: []string{err.Error()}}, nil
	}
	if len(spec.Nodes) == 0 {
		return domain.QualityReport{Accepted: false, Feedback: "图中至少需要一个节点", Findings: []string{"empty diagram"}}, nil
	}
	if _, err := r.engine.RenderXML(spec); err != nil {
		return domain.QualityReport{Accepted: false, Feedback: "Draw.io XML 渲染失败", Findings: []string{err.Error()}}, nil
	}
	return domain.QualityReport{Accepted: true, Feedback: "DiagramSpec 与 draw.io XML 校验通过"}, nil
}

// SemanticDiagramReviewer composes the deterministic DiagramSpec/XML gate
// with Eino's constrained business-semantic review graph. A model can reject
// an incomplete business process, but it can never accept malformed drawing
// data because structural validation runs first and remains authoritative.
type SemanticDiagramReviewer struct {
	structural *DiagramReviewer
	semantic   *eino.SemanticQualityGraph
}

func NewSemanticDiagramReviewer(engine *diagram.Engine, chat ports.ChatModel) (*SemanticDiagramReviewer, error) {
	structural, err := NewDiagramReviewer(engine)
	if err != nil {
		return nil, err
	}
	semantic, err := eino.NewSemanticQualityGraph(chat)
	if err != nil {
		return nil, err
	}
	return &SemanticDiagramReviewer{structural: structural, semantic: semantic}, nil
}

func (r *SemanticDiagramReviewer) Review(ctx context.Context, plan domain.Plan, result domain.ExecutionResult) (domain.QualityReport, error) {
	if r == nil || r.structural == nil || r.semantic == nil {
		return domain.QualityReport{}, fmt.Errorf("semantic diagram reviewer is required")
	}
	structural, err := r.structural.Review(ctx, plan, result)
	if err != nil || !structural.Accepted {
		return structural, err
	}
	spec, err := decodeArtifactSpec(result.Artifact["diagram_spec"])
	if err != nil {
		return domain.QualityReport{}, fmt.Errorf("decode structurally accepted DiagramSpec: %w", err)
	}
	task := strings.TrimSpace(stringValue(plan.Payload["diagram_request"]))
	if task == "" {
		task = strings.TrimSpace(plan.Goal)
	}
	report, err := r.semantic.Review(ctx, eino.QualityReviewInput{
		Task: task, PlanGoal: plan.Goal, Steps: append([]string(nil), plan.Steps...), Spec: spec,
	})
	if err != nil {
		return domain.QualityReport{}, fmt.Errorf("semantic diagram review: %w", err)
	}
	return domain.QualityReport{Accepted: report.Accepted, Feedback: report.Feedback, Findings: append([]string(nil), report.Findings...)}, nil
}

func decodePlan(reply ports.ChatReply) (domain.Plan, error) {
	if len(reply.ToolCalls) > 0 {
		return domain.Plan{}, fmt.Errorf("drawing plan response must be JSON, not tool calls")
	}
	raw := stripFence(reply.Content)
	if !strings.HasPrefix(raw, "{") {
		return domain.Plan{}, fmt.Errorf("drawing plan JSON object is required")
	}
	var decoded struct {
		Goal    string         `json:"goal"`
		Steps   []string       `json:"steps"`
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return domain.Plan{}, fmt.Errorf("decode drawing plan JSON: %w", err)
	}
	return domain.Plan{Goal: decoded.Goal, Steps: decoded.Steps, Payload: decoded.Payload}, nil
}

func decodeArtifactSpec(value any) (diagram.DiagramSpec, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return diagram.DiagramSpec{}, err
	}
	var spec diagram.DiagramSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return diagram.DiagramSpec{}, err
	}
	return spec, nil
}

func encodeJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func stringValue(value any) string {
	stringValue, _ := value.(string)
	return stringValue
}

func stripFence(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "```") {
		return raw
	}
	if newline := strings.IndexByte(raw, '\n'); newline >= 0 {
		raw = strings.TrimSpace(raw[newline+1:])
	}
	return strings.TrimSpace(strings.TrimSuffix(raw, "```"))
}
