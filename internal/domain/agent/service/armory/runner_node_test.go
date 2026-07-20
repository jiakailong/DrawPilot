package armory

import (
	"context"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
	"drawpilot/internal/domain/workflow"
)

func TestRunnerNodeCompilesSelectedVersionedWorkflow(t *testing.T) {
	compiled := &runnerNodeTestAgent{name: "compiled-root"}
	compiler := &runnerNodeTestCompiler{result: compiled}
	runnerFactory := &runnerNodeTestFactory{runner: runnerNodeTestRunner{}}
	registry := ports.NewInMemoryAgentRegistry()
	node := NewRunnerNode(runnerFactory, registry, compiler)
	dynamic := NewDynamicContext()
	dynamic.AddAgent(&runnerNodeTestAgent{name: "analyst"})

	registered, err := node.Apply(context.Background(), model.ArmoryCommand{Table: model.AiAgentConfigTable{
		AppName: "drawpilot",
		Agent:   model.AgentSummary{AgentID: "draw", AgentName: "DrawPilot"},
		Module: model.AgentModule{
			WorkflowDefinitions: []workflow.Definition{{
				ID: "chat", Version: "v2",
				Root: workflow.Sequential("root", workflow.Agent("analyze", "analyst")),
			}},
			Runner: model.RunnerConfig{WorkflowDefinitionID: "chat", WorkflowVersion: "v2"},
		},
	}}, dynamic)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if compiler.definition.ID != "chat" || compiler.definition.Version != "v2" {
		t.Fatalf("compiler selected definition = %#v, want chat@v2", compiler.definition)
	}
	if compiler.agents["analyst"] == nil {
		t.Fatalf("compiler did not receive assembled agent bindings: %#v", compiler.agents)
	}
	if runnerFactory.agent != compiled {
		t.Fatalf("runner agent = %T(%v), want compiled workflow", runnerFactory.agent, runnerFactory.agent)
	}
	if registered.Runner == nil {
		t.Fatal("registered runner is nil")
	}
}

func TestRunnerNodeBuildsOneRuntimeForEachEnabledADKRoute(t *testing.T) {
	compiled := &runnerNodeTestAgent{name: "compiled-root"}
	compiler := &runnerNodeTestCompiler{result: compiled}
	runnerFactory := &runnerNodeTestRuntimeFactory{runnerNodeTestFactory: runnerNodeTestFactory{runner: runnerNodeTestRunner{}}}
	registry := ports.NewInMemoryAgentRegistry()
	node := NewRunnerNode(runnerFactory, registry, compiler)
	dynamic := NewDynamicContext()
	dynamic.AddAgent(&runnerNodeTestAgent{name: "analyst"})

	registered, err := node.Apply(context.Background(), model.ArmoryCommand{Table: model.AiAgentConfigTable{
		AppName: "drawpilot",
		Agent:   model.AgentSummary{AgentID: "draw", AgentName: "DrawPilot"},
		Module: model.AgentModule{
			WorkflowDefinitions: []workflow.Definition{
				{ID: "chat", Version: "v1", Digest: "chat-digest", Root: workflow.Agent("chat-agent", "analyst")},
				{ID: "research", Version: "v1", Digest: "research-digest", Root: workflow.Agent("research-agent", "analyst")},
			},
			WorkflowRouting: []model.WorkflowRouteConfig{
				{Intent: "simple_generate", WorkflowID: "chat", WorkflowVersion: "v1", Executor: "adk_v2", Priority: 100, Enabled: true},
				{Intent: "research_generate", WorkflowID: "research", WorkflowVersion: "v1", Executor: "adk_v2", Priority: 100, Enabled: true},
			},
			Runner: model.RunnerConfig{WorkflowDefinitionID: "chat", WorkflowVersion: "v1"},
		},
	}}, dynamic)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(registered.WorkflowRuntimes) != 2 {
		t.Fatalf("workflow runtimes = %#v, want two enabled ADK targets", registered.WorkflowRuntimes)
	}
	got := map[string]routing.WorkflowRef{}
	for _, runtime := range registered.WorkflowRuntimes {
		got[runtime.Binding.ID+":"+runtime.Binding.Version] = runtime.Binding
	}
	if got["chat:v1"].Digest != "chat-digest" || got["research:v1"].Digest != "research-digest" {
		t.Fatalf("runtime bindings = %#v", got)
	}
	if runnerFactory.compiled["research:v1"] == 0 {
		t.Fatalf("compiled runtimes = %#v, want research workflow", runnerFactory.compiled)
	}
}

func TestRunnerNodeExposesDynamicCompilerOnlyForEnabledPolicy(t *testing.T) {
	compiled := &runnerNodeTestAgent{name: "compiled-root"}
	compiler := &runnerNodeTestCompiler{result: compiled}
	runnerFactory := &runnerNodeTestRuntimeFactory{runnerNodeTestFactory: runnerNodeTestFactory{runner: runnerNodeTestRunner{}}}
	registry := ports.NewInMemoryAgentRegistry()
	node := NewRunnerNode(runnerFactory, registry, compiler)
	dynamic := NewDynamicContext()
	dynamic.AddAgent(&runnerNodeTestAgent{name: "analyst"})

	registered, err := node.Apply(context.Background(), model.ArmoryCommand{Table: model.AiAgentConfigTable{
		AppName: "drawpilot",
		Agent:   model.AgentSummary{AgentID: "draw", AgentName: "DrawPilot"},
		Module: model.AgentModule{
			WorkflowDefinitions: []workflow.Definition{{
				ID: "chat", Version: "v1", Root: workflow.Agent("chat-agent", "analyst"),
			}},
			DynamicWorkflow: model.DynamicWorkflowConfig{
				Enabled: true, AllowedAgentRefs: []string{"analyst"}, MaxDepth: 4, MaxNodes: 8, MaxParallelism: 3, MaxLoopIterations: 3,
			},
			Runner: model.RunnerConfig{WorkflowDefinitionID: "chat", WorkflowVersion: "v1"},
		},
	}}, dynamic)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if registered.DynamicWorkflowCompiler == nil {
		t.Fatal("DynamicWorkflowCompiler is nil")
	}
	definition, err := workflow.NewDefinition("dynamic/run-1", "v1", workflow.Agent("dynamic-agent", "analyst"))
	if err != nil {
		t.Fatalf("NewDefinition() error = %v", err)
	}
	if _, err := registered.DynamicWorkflowCompiler.CompileDynamic(context.Background(), definition); err != nil {
		t.Fatalf("CompileDynamic() error = %v", err)
	}
	if runnerFactory.compiled["dynamic/run-1:v1"] != 1 {
		t.Fatalf("compiled = %#v, want dynamic definition", runnerFactory.compiled)
	}
}

func TestRunnerNodeRejectsNonDefaultADKRouteWithoutRuntimeCompiler(t *testing.T) {
	compiled := &runnerNodeTestAgent{name: "compiled-root"}
	compiler := &runnerNodeTestCompiler{result: compiled}
	runnerFactory := &runnerNodeTestFactory{runner: runnerNodeTestRunner{}}
	registry := ports.NewInMemoryAgentRegistry()
	node := NewRunnerNode(runnerFactory, registry, compiler)
	dynamic := NewDynamicContext()
	dynamic.AddAgent(&runnerNodeTestAgent{name: "analyst"})

	_, err := node.Apply(context.Background(), model.ArmoryCommand{Table: model.AiAgentConfigTable{
		AppName: "drawpilot",
		Agent:   model.AgentSummary{AgentID: "draw", AgentName: "DrawPilot"},
		Module: model.AgentModule{
			WorkflowDefinitions: []workflow.Definition{
				{ID: "chat", Version: "v1", Root: workflow.Agent("chat-agent", "analyst")},
				{ID: "research", Version: "v1", Root: workflow.Agent("research-agent", "analyst")},
			},
			WorkflowRouting: []model.WorkflowRouteConfig{
				{Intent: "research_generate", WorkflowID: "research", WorkflowVersion: "v1", Executor: "adk_v2", Enabled: true},
			},
			Runner: model.RunnerConfig{WorkflowDefinitionID: "chat", WorkflowVersion: "v1"},
		},
	}}, dynamic)
	if err == nil || !strings.Contains(err.Error(), "workflow runtime compiler") {
		t.Fatalf("Apply() error = %v", err)
	}
}

type runnerNodeTestAgent struct{ name string }

func (a *runnerNodeTestAgent) Name() string { return a.name }

type runnerNodeTestCompiler struct {
	definition workflow.Definition
	agents     map[string]ports.Agent
	result     ports.Agent
}

func (c *runnerNodeTestCompiler) CompileWorkflow(_ context.Context, definition workflow.Definition, agents map[string]ports.Agent) (ports.Agent, error) {
	c.definition = definition
	c.agents = agents
	return c.result, nil
}

type runnerNodeTestFactory struct {
	agent  ports.Agent
	runner model.Runner
}

func (f *runnerNodeTestFactory) NewRunner(_ context.Context, _ string, agent ports.Agent, _ []string) (model.Runner, error) {
	f.agent = agent
	return f.runner, nil
}

type runnerNodeTestRuntimeFactory struct {
	runnerNodeTestFactory
	compiled map[string]int
}

func (f *runnerNodeTestRuntimeFactory) CompileRunner(_ context.Context, _ string, definition workflow.Definition, _ map[string]ports.Agent, _ []string) (model.Runner, error) {
	if f.compiled == nil {
		f.compiled = make(map[string]int)
	}
	f.compiled[definition.ID+":"+definition.Version]++
	return f.runner, nil
}

type runnerNodeTestRunner struct{}

func (runnerNodeTestRunner) CreateSession(string) (string, error) { return "session", nil }
func (runnerNodeTestRunner) Run(string, string, model.ChatContent) ([]string, error) {
	return nil, nil
}
func (runnerNodeTestRunner) Stream(context.Context, string, string, model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string)
	errs := make(chan error)
	close(outputs)
	close(errs)
	return outputs, errs
}
