package eino

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/infrastructure/diagram"
	"github.com/cloudwego/eino/compose"
)

const semanticQualitySystemPrompt = `你是 DrawPilot 的业务语义质量审查智能体。
请依据用户任务、规划目标、执行步骤与结构化 DiagramSpec，审查流程图是否完整表达了业务需求：关键角色、业务动作、顺序关系、分支/异常路径以及关键连线是否覆盖。
只输出 JSON 对象，字段只能为 accepted、feedback、findings。accepted 为布尔值；feedback 必须是简洁、可执行的中文反馈；findings 是具体问题数组。不要输出 Markdown、XML、代码块或工具调用。`

// QualityReviewInput is the read-only evidence sent to the semantic review
// graph. It never carries a mutable session or raw Draw.io XML.
type QualityReviewInput struct {
	Task     string
	PlanGoal string
	Steps    []string
	Spec     diagram.DiagramSpec
}

// QualityReviewReport is intentionally framework-neutral so the domain
// orchestration adapter can translate it to its QualityReport value.
type QualityReviewReport struct {
	Accepted bool
	Feedback string
	Findings []string
}

// SemanticQualityGraph is an Eino capability graph that constrains an LLM to
// business-semantic review. Deterministic schema/render checks remain outside
// this graph and must run before it can accept an artifact.
type SemanticQualityGraph struct {
	runnable compose.Runnable[QualityReviewInput, QualityReviewReport]
}

func NewSemanticQualityGraph(chat ports.ChatModel) (*SemanticQualityGraph, error) {
	if chat == nil {
		return nil, fmt.Errorf("semantic quality chat model is required")
	}

	chain := compose.NewChain[QualityReviewInput, QualityReviewReport]()
	chain.AppendLambda(compose.InvokableLambda(func(_ context.Context, input QualityReviewInput) (qualityReviewPrompt, error) {
		return buildQualityReviewPrompt(input)
	}))
	chain.AppendLambda(compose.InvokableLambda(func(ctx context.Context, input qualityReviewPrompt) (QualityReviewReport, error) {
		reply, err := chat.Generate(ctx, []ports.ChatMessage{
			{Role: ports.ChatRoleSystem, Content: semanticQualitySystemPrompt},
			{Role: ports.ChatRoleUser, Content: input.content},
		})
		if err != nil {
			return QualityReviewReport{}, fmt.Errorf("request semantic quality review: %w", err)
		}
		if len(reply.ToolCalls) > 0 {
			return QualityReviewReport{}, fmt.Errorf("semantic quality review must be JSON, not tool calls")
		}
		return decodeQualityReviewReport(reply.Content)
	}))

	runnable, err := chain.Compile(context.Background())
	if err != nil {
		return nil, fmt.Errorf("compile semantic quality graph: %w", err)
	}
	return &SemanticQualityGraph{runnable: runnable}, nil
}

func (g *SemanticQualityGraph) Review(ctx context.Context, input QualityReviewInput) (QualityReviewReport, error) {
	if g == nil || g.runnable == nil {
		return QualityReviewReport{}, fmt.Errorf("semantic quality graph is required")
	}
	return g.runnable.Invoke(ctx, input)
}

type qualityReviewPrompt struct{ content string }

func buildQualityReviewPrompt(input QualityReviewInput) (qualityReviewPrompt, error) {
	input.Task = strings.TrimSpace(input.Task)
	if input.Task == "" {
		return qualityReviewPrompt{}, fmt.Errorf("quality review task is required")
	}
	if len(input.Spec.Nodes) == 0 {
		return qualityReviewPrompt{}, fmt.Errorf("quality review DiagramSpec must contain a node")
	}
	payload, err := json.Marshal(struct {
		Task     string              `json:"task"`
		PlanGoal string              `json:"plan_goal"`
		Steps    []string            `json:"steps"`
		Spec     diagram.DiagramSpec `json:"diagram_spec"`
	}{
		Task:     input.Task,
		PlanGoal: strings.TrimSpace(input.PlanGoal),
		Steps:    append([]string(nil), input.Steps...),
		Spec:     input.Spec,
	})
	if err != nil {
		return qualityReviewPrompt{}, fmt.Errorf("encode semantic quality evidence: %w", err)
	}
	return qualityReviewPrompt{content: string(payload)}, nil
}

func decodeQualityReviewReport(raw string) (QualityReviewReport, error) {
	raw = stripJSONFence(raw)
	if !strings.HasPrefix(raw, "{") {
		return QualityReviewReport{}, fmt.Errorf("semantic quality review JSON object is required")
	}
	var decoded struct {
		Accepted *bool    `json:"accepted"`
		Feedback string   `json:"feedback"`
		Findings []string `json:"findings"`
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return QualityReviewReport{}, fmt.Errorf("decode semantic quality review JSON: %w", err)
	}
	if err := ensureQualityReviewJSONEOF(decoder); err != nil {
		return QualityReviewReport{}, err
	}
	if decoded.Accepted == nil {
		return QualityReviewReport{}, fmt.Errorf("semantic quality review accepted is required")
	}
	feedback := strings.TrimSpace(decoded.Feedback)
	if feedback == "" {
		return QualityReviewReport{}, fmt.Errorf("semantic quality review feedback is required")
	}
	findings := make([]string, 0, len(decoded.Findings))
	for _, finding := range decoded.Findings {
		if finding = strings.TrimSpace(finding); finding != "" {
			findings = append(findings, finding)
		}
	}
	return QualityReviewReport{Accepted: *decoded.Accepted, Feedback: feedback, Findings: findings}, nil
}

func ensureQualityReviewJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if err == io.EOF {
		return nil
	}
	if err == nil {
		return fmt.Errorf("semantic quality review must contain one JSON object")
	}
	return fmt.Errorf("decode semantic quality review JSON suffix: %w", err)
}
