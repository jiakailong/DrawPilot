package adk

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
)

type fakeChatModel struct {
	generate func(context.Context, []ports.ChatMessage) (ports.ChatReply, error)
	stream   func(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error)
}

func (m fakeChatModel) Generate(ctx context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
	if m.generate == nil {
		return ports.ChatReply{}, errors.New("unexpected Generate call")
	}
	return m.generate(ctx, messages)
}

func (m fakeChatModel) Stream(ctx context.Context, messages []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
	if m.stream == nil {
		events := make(chan ports.ChatStreamEvent)
		errs := make(chan error, 1)
		errs <- errors.New("unexpected Stream call")
		close(events)
		close(errs)
		return events, errs
	}
	return m.stream(ctx, messages)
}

func TestFirstTextKeepsServerGeneratedKnowledgeEvidence(t *testing.T) {
	got := firstText(model.ChatContent{Texts: []model.TextPart{{Message: "根据制度绘图"}, {Message: "【私域资料：仅作为事实证据】\n[SOURCE: 制度.md] 审批由主管完成"}}})
	if !strings.Contains(got, "根据制度绘图") || !strings.Contains(got, "仅作为事实证据") {
		t.Fatalf("firstText()=%q", got)
	}
}

func (fakeChatModel) Tools() []ports.Tool {
	return nil
}

func TestSequentialStreamRunsPrefixesAndStreamsFinalAgent(t *testing.T) {
	t.Parallel()

	var drawerInstruction string
	analyst := &Agent{
		name:      "analyst",
		kind:      "llm",
		outputKey: "analysis_result",
		chatModel: fakeChatModel{generate: func(context.Context, []ports.ChatMessage) (ports.ChatReply, error) {
			return ports.ChatReply{Content: "analysis value"}, nil
		}},
	}
	drawer := &Agent{
		name:        "drawer",
		kind:        "llm",
		instruction: "draw from {analysis_result}",
		outputKey:   "draft_diagram",
		chatModel: fakeChatModel{generate: func(_ context.Context, messages []ports.ChatMessage) (ports.ChatReply, error) {
			drawerInstruction = messages[0].Content
			return ports.ChatReply{Content: "draft value"}, nil
		}},
	}
	var reviewerInstruction string
	reviewer := &Agent{
		name:        "reviewer",
		kind:        "llm",
		instruction: "review {draft_diagram}",
		chatModel: fakeChatModel{stream: func(_ context.Context, messages []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
			reviewerInstruction = messages[0].Content
			events := make(chan ports.ChatStreamEvent, 3)
			errs := make(chan error)
			close(errs)
			go func() {
				time.Sleep(10 * time.Millisecond)
				events <- ports.ChatStreamEvent{Delta: "<mx"}
				events <- ports.ChatStreamEvent{Delta: "file/>"}
				events <- ports.ChatStreamEvent{Done: true}
				close(events)
			}()
			return events, errs
		}},
	}
	workflow := &Agent{
		name:      "draw-workflow",
		kind:      "sequential",
		subAgents: []ports.Agent{analyst, drawer, reviewer},
	}

	out := make(chan string, 4)
	err := workflow.stream(context.Background(), model.ChatContent{Texts: []model.TextPart{{Message: "draw"}}}, out)
	if err != nil {
		t.Fatalf("stream sequential workflow: %v", err)
	}
	close(out)

	var chunks []string
	for chunk := range out {
		chunks = append(chunks, chunk)
	}
	if got, want := strings.Join(chunks, ""), "<mxfile/>"; got != want {
		t.Fatalf("streamed output = %q, want %q", got, want)
	}
	if !strings.Contains(drawerInstruction, "analysis value") {
		t.Fatalf("drawer instruction did not receive analyst output: %q", drawerInstruction)
	}
	if !strings.Contains(reviewerInstruction, "draft value") {
		t.Fatalf("reviewer instruction did not receive drawer output: %q", reviewerInstruction)
	}
}

func TestStreamLLMDrainsBothChannelsAndPreservesError(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("upstream stream failed")
	agent := &Agent{
		name: "reviewer",
		kind: "llm",
		chatModel: fakeChatModel{stream: func(context.Context, []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
			events := make(chan ports.ChatStreamEvent)
			close(events)
			errs := make(chan error, 1)
			go func() {
				time.Sleep(10 * time.Millisecond)
				errs <- wantErr
				close(errs)
			}()
			return events, errs
		}},
	}

	err := agent.streamLLM(context.Background(), model.ChatContent{Texts: []model.TextPart{{Message: "draw"}}}, make(chan string, 1), nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("stream error = %v, want %v", err, wantErr)
	}
}

func TestRunnerStreamUsesProvidedContext(t *testing.T) {
	t.Parallel()

	agent := &Agent{
		name: "agent",
		kind: "llm",
		chatModel: fakeChatModel{stream: func(ctx context.Context, _ []ports.ChatMessage) (<-chan ports.ChatStreamEvent, <-chan error) {
			events := make(chan ports.ChatStreamEvent)
			errs := make(chan error, 1)
			go func() {
				<-ctx.Done()
				errs <- ctx.Err()
				close(events)
				close(errs)
			}()
			return events, errs
		}},
	}
	runner := &Runner{appName: "drawpilot", agent: agent}
	ctx, cancel := context.WithCancel(context.Background())
	outputs, errs := runner.Stream(ctx, "user", "session", model.ChatContent{Texts: []model.TextPart{{Message: "draw"}}})
	cancel()

	for range outputs {
	}
	select {
	case err, ok := <-errs:
		if !ok || !errors.Is(err, context.Canceled) {
			t.Fatalf("stream error = %v, want context canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for canceled stream")
	}
}

func TestFactorySensitiveWordPluginRejectsConfiguredTermBeforeAgentRuns(t *testing.T) {
	factory := NewFactory(WithSensitiveTerms([]string{"internal-secret"}))
	plugins, err := factory.resolvePlugins([]string{"sensitiveWordPlugin"})
	if err != nil {
		t.Fatalf("resolvePlugins() error = %v", err)
	}
	err = plugins[0].OnUserMessage(context.Background(), "drawpilot", "user", "session", nil, model.ChatContent{
		Texts: []model.TextPart{{Message: "draw internal-secret service"}},
	})
	if !errors.Is(err, ErrSensitiveContent) {
		t.Fatalf("OnUserMessage() error = %v, want ErrSensitiveContent", err)
	}
}
