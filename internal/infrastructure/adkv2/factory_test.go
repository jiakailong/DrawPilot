package adkv2

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/workflow"
	"go.uber.org/zap"
)

func TestFactoryRunsRealADKv2ToolLoopThroughPortRouter(t *testing.T) {
	chat := &toolLoopChatModel{}
	router := &fakeToolRouter{}
	factory := NewFactory(WithLogger(zap.NewNop()))
	factory.UseToolRouter(router)
	agent, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "drawer", Instruction: "draw"}, chat)
	if err != nil {
		t.Fatalf("NewLLMAgent() error = %v", err)
	}
	runner, err := factory.NewRunner(context.Background(), "drawpilot", agent, nil)
	if err != nil {
		t.Fatalf("NewRunner() error = %v", err)
	}
	sessionID, err := runner.CreateSession("user")
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	outputs, err := runner.Run("user", sessionID, model.ChatContent{Texts: []model.TextPart{{Message: "绘图"}}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "绘图完成" {
		t.Fatalf("outputs = %#v, want final answer", outputs)
	}
	if router.name != "diagram.generate" || !strings.Contains(router.arguments, "spec") {
		t.Fatalf("router call = %q %q", router.name, router.arguments)
	}
}

func TestFactoryV2SensitivePluginBlocksBeforeModel(t *testing.T) {
	chat := &toolLoopChatModel{}
	factory := NewFactory(WithLogger(zap.NewNop()), WithSensitiveTerms([]string{"禁止词"}))
	factory.UseToolRouter(&fakeToolRouter{})
	agent, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "drawer"}, chat)
	if err != nil {
		t.Fatalf("NewLLMAgent() error = %v", err)
	}
	runner, err := factory.NewRunner(context.Background(), "drawpilot", agent, []string{"sensitiveWordPlugin"})
	if err != nil {
		t.Fatalf("NewRunner() error = %v", err)
	}
	sessionID, _ := runner.CreateSession("user")
	_, err = runner.Run("user", sessionID, model.ChatContent{Texts: []model.TextPart{{Message: "禁止词"}}})
	if err == nil || !strings.Contains(err.Error(), "sensitive content") {
		t.Fatalf("Run() error = %v, want sensitive content failure", err)
	}
}

func TestADKv2RunnersCreatedByOneFactoryShareSessionService(t *testing.T) {
	factory := NewFactory(WithLogger(zap.NewNop()))
	firstAgent, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "first"}, &streamOnlyChat{output: "first"})
	if err != nil {
		t.Fatalf("NewLLMAgent(first) error = %v", err)
	}
	secondAgent, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "second"}, &streamOnlyChat{output: "second"})
	if err != nil {
		t.Fatalf("NewLLMAgent(second) error = %v", err)
	}
	first, err := factory.NewRunner(context.Background(), "drawpilot", firstAgent, nil)
	if err != nil {
		t.Fatalf("NewRunner(first) error = %v", err)
	}
	second, err := factory.NewRunner(context.Background(), "drawpilot", secondAgent, nil)
	if err != nil {
		t.Fatalf("NewRunner(second) error = %v", err)
	}
	sessionID, err := first.CreateSession("user")
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	outputs, err := second.Run("user", sessionID, model.ChatContent{Texts: []model.TextPart{{Message: "draw"}}})
	if err != nil {
		t.Fatalf("second.Run() with first session error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "second" {
		t.Fatalf("outputs = %#v, want second output", outputs)
	}
}

func TestFactoryStreamsOnlyTerminalWorkflowAgentOutput(t *testing.T) {
	const expectedXML = `<mxfile><diagram id="final" name="Page-1"><mxGraphModel><root/></mxGraphModel></diagram></mxfile>`
	factory := NewFactory(WithLogger(zap.NewNop()))
	analyst, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "analyst", Instruction: "分析用户请求", OutputKey: "analysis"}, &streamOnlyChat{output: "分析结果"})
	if err != nil {
		t.Fatalf("NewLLMAgent(analyst) error = %v", err)
	}
	drawer, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "drawer", Instruction: "根据 {analysis} 绘图", OutputKey: "draft"}, &streamOnlyChat{output: "草稿"})
	if err != nil {
		t.Fatalf("NewLLMAgent(drawer) error = %v", err)
	}
	reviewer, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "reviewer", Instruction: "检查 {draft}", OutputKey: "final"}, &streamOnlyChat{output: "绘图完成：\n```xml\n" + expectedXML + "\n```"})
	if err != nil {
		t.Fatalf("NewLLMAgent(reviewer) error = %v", err)
	}
	definition, err := workflow.NewDefinition("chat", "v1", workflow.Sequential("root",
		workflow.Agent("analyse", "analyst"), workflow.Agent("draw", "drawer"), workflow.Agent("review", "reviewer"),
	))
	if err != nil {
		t.Fatalf("NewDefinition() error = %v", err)
	}
	root, err := factory.CompileWorkflow(context.Background(), definition, map[string]ports.Agent{"analyst": analyst, "drawer": drawer, "reviewer": reviewer})
	if err != nil {
		t.Fatalf("CompileWorkflow() error = %v", err)
	}
	runner, err := factory.NewRunner(context.Background(), "drawpilot", root, nil)
	if err != nil {
		t.Fatalf("NewRunner() error = %v", err)
	}
	sessionID, err := runner.CreateSession("user")
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	outputs, errs := runner.Stream(context.Background(), "user", sessionID, model.ChatContent{Texts: []model.TextPart{{Message: "绘图"}}})
	var got []string
	for outputs != nil || errs != nil {
		select {
		case output, ok := <-outputs:
			if !ok {
				outputs = nil
				continue
			}
			got = append(got, output)
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				t.Fatalf("Stream() error = %v", err)
			}
		}
	}
	if len(got) != 1 || got[0] != expectedXML {
		t.Fatalf("streamed outputs = %#v, want normalized Draw.io XML", got)
	}
}

func TestFactoryStreamsWorkflowStateIntoFollowingInstructionAfterSplitCompletion(t *testing.T) {
	const expectedXML = `<mxfile><diagram id="final" name="Page-1"><mxGraphModel><root/></mxGraphModel></diagram></mxfile>`
	factory := NewFactory(WithLogger(zap.NewNop()))
	analyst, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "analyst", OutputKey: "analysis"}, &splitStreamChat{chunks: []ports.ChatStreamEvent{{Delta: "登录流程"}, {Done: true}}})
	if err != nil {
		t.Fatalf("NewLLMAgent(analyst) error = %v", err)
	}
	drawer, err := factory.NewLLMAgent(context.Background(), model.AgentConfig{Name: "drawer", Instruction: "根据 {analysis} 绘图", OutputKey: "draft"}, &splitStreamChat{chunks: []ports.ChatStreamEvent{{Delta: expectedXML}, {Done: true}}})
	if err != nil {
		t.Fatalf("NewLLMAgent(drawer) error = %v", err)
	}
	definition, err := workflow.NewDefinition("stream-state", "v1", workflow.Sequential("root", workflow.Agent("analyse", "analyst"), workflow.Agent("draw", "drawer")))
	if err != nil {
		t.Fatalf("NewDefinition() error = %v", err)
	}
	root, err := factory.CompileWorkflow(context.Background(), definition, map[string]ports.Agent{"analyst": analyst, "drawer": drawer})
	if err != nil {
		t.Fatalf("CompileWorkflow() error = %v", err)
	}
	runner, err := factory.NewRunner(context.Background(), "drawpilot", root, nil)
	if err != nil {
		t.Fatalf("NewRunner() error = %v", err)
	}
	sessionID, err := runner.CreateSession("user")
	if err != nil {
		t.Fatalf("CreateSession() error = %v", err)
	}
	outputs, errs := runner.Stream(context.Background(), "user", sessionID, model.ChatContent{Texts: []model.TextPart{{Message: "绘图"}}})
	var got []string
	for outputs != nil || errs != nil {
		select {
		case output, ok := <-outputs:
			if !ok {
				outputs = nil
				continue
			}
			got = append(got, output)
		case streamErr, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if streamErr != nil {
				t.Fatalf("Stream() error = %v", streamErr)
			}
		}
	}
	if len(got) != 1 || got[0] != expectedXML {
		t.Fatalf("streamed outputs = %#v, want %q", got, expectedXML)
	}
}

type toolLoopChatModel struct{ calls int }

func (m *toolLoopChatModel) Generate(_ context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
	m.calls++
	for _, message := range messages {
		if message.Role == ports.ChatRoleTool {
			return ports.ChatReply{Content: "绘图完成"}, nil
		}
	}
	return ports.ChatReply{ToolCalls: []ports.ChatToolCall{{ID: "call-1", Name: "diagram.generate", Arguments: `{"spec":{"nodes":[]}}`}}}, nil
}

func (*toolLoopChatModel) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent)
	errs := make(chan error)
	close(events)
	close(errs)
	return events, errs
}

func (*toolLoopChatModel) Tools() []ports.Tool {
	return []ports.Tool{namedTool{name: "diagram.generate"}}
}

type namedTool struct{ name string }

func (t namedTool) Name() string { return t.name }

type fakeToolRouter struct {
	name      string
	arguments string
}

type streamOnlyChat struct{ output string }

func (c *streamOnlyChat) Generate(context.Context, []ports.ChatMessage) (ports.ChatReply, error) {
	return ports.ChatReply{Content: c.output}, nil
}

func (c *streamOnlyChat) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent, 1)
	errs := make(chan error)
	events <- ports.ChatStreamEvent{Delta: c.output, Done: true}
	close(events)
	close(errs)
	return events, errs
}

func (*streamOnlyChat) Tools() []ports.Tool { return nil }

type splitStreamChat struct{ chunks []ports.ChatStreamEvent }

func (c *splitStreamChat) Generate(context.Context, []ports.ChatMessage) (ports.ChatReply, error) {
	return ports.ChatReply{}, nil
}

func (c *splitStreamChat) Stream(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	events := make(chan ports.ChatStreamEvent, len(c.chunks))
	errs := make(chan error)
	for _, chunk := range c.chunks {
		events <- chunk
	}
	close(events)
	close(errs)
	return events, errs
}

func (*splitStreamChat) Tools() []ports.Tool { return nil }

func (r *fakeToolRouter) CallTool(_ context.Context, name, arguments string) (string, error) {
	r.name, r.arguments = name, arguments
	return `{"xml":"<mxfile/>"}`, nil
}
