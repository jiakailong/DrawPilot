package adkv2

import (
	"context"
	"iter"
	"sync"
	"testing"

	"drawpilot/internal/domain/workflow"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/genai"
)

func TestCompilerRunsCompositeRuleTreeWithRealADKv2Runner(t *testing.T) {
	var (
		mu    sync.Mutex
		calls = map[string]int{}
	)
	newLeaf := func(name string) adkagent.Agent {
		t.Helper()
		leaf, err := adkagent.New(adkagent.Config{
			Name: name,
			Run: func(adkagent.InvocationContext) iter.Seq2[*session.Event, error] {
				return func(yield func(*session.Event, error) bool) {
					mu.Lock()
					calls[name]++
					mu.Unlock()
				}
			},
		})
		if err != nil {
			t.Fatalf("new leaf %q: %v", name, err)
		}
		return leaf
	}

	definition, err := workflow.NewDefinition("draw-plan", "v1", workflow.Sequential("root",
		workflow.Agent("analyse", "analyse"),
		workflow.Parallel("research", workflow.Agent("search", "search"), workflow.Agent("template", "template")),
		workflow.FixedLoop("refine", 2, workflow.Agent("review", "review")),
	))
	if err != nil {
		t.Fatalf("NewDefinition() error = %v", err)
	}

	root, err := NewCompiler(Bindings{Agents: map[string]adkagent.Agent{
		"analyse":  newLeaf("analyse"),
		"search":   newLeaf("search"),
		"template": newLeaf("template"),
		"review":   newLeaf("review"),
	}}).Compile(definition)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}

	service := session.InMemoryService()
	adkRunner, err := runner.New(runner.Config{
		AppName:        "drawpilot-test",
		Agent:          root,
		SessionService: service,
	})
	if err != nil {
		t.Fatalf("runner.New() error = %v", err)
	}
	if _, err := service.Create(context.Background(), &session.CreateRequest{
		AppName: "drawpilot-test", UserID: "user", SessionID: "session",
	}); err != nil {
		t.Fatalf("session.Create() error = %v", err)
	}
	for _, err := range adkRunner.Run(context.Background(), "user", "session", genai.NewContentFromText("draw", genai.RoleUser), adkagent.RunConfig{}) {
		if err != nil {
			t.Fatalf("Runner.Run() error = %v", err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	for _, name := range []string{"analyse", "search", "template"} {
		if calls[name] != 1 {
			t.Errorf("calls[%q] = %d, want 1", name, calls[name])
		}
	}
	if calls["review"] != 2 {
		t.Errorf("calls[review] = %d, want 2", calls["review"])
	}
}

func TestCompilerWrapsRepeatedReferenceWithUniqueRuleNodeNames(t *testing.T) {
	target, err := adkagent.New(adkagent.Config{Name: "drawer"})
	if err != nil {
		t.Fatalf("agent.New() error = %v", err)
	}
	definition, err := workflow.NewDefinition("candidates", "v1", workflow.Parallel("candidates",
		workflow.Agent("primary-draft", "drawer"),
		workflow.Agent("alternative-draft", "drawer"),
	))
	if err != nil {
		t.Fatalf("NewDefinition() error = %v", err)
	}
	root, err := NewCompiler(Bindings{Agents: map[string]adkagent.Agent{"drawer": target}}).Compile(definition)
	if err != nil {
		t.Fatalf("Compile() error = %v", err)
	}
	children := root.SubAgents()
	if len(children) != 2 {
		t.Fatalf("child count = %d, want 2", len(children))
	}
	if children[0].Name() != "primary-draft" || children[1].Name() != "alternative-draft" {
		t.Fatalf("compiled child names = %q, %q, want unique rule node IDs", children[0].Name(), children[1].Name())
	}
}
