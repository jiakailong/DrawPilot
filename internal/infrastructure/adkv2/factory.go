package adkv2

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"strings"
	"sync/atomic"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/workflow"
	"go.uber.org/zap"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/agent/workflowagents/loopagent"
	"google.golang.org/adk/v2/agent/workflowagents/parallelagent"
	"google.golang.org/adk/v2/agent/workflowagents/sequentialagent"
	"google.golang.org/adk/v2/plugin"
	adkrunner "google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/session"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

// Factory implements the existing Armory ports using real Google ADK v2
// agents and runners. This lets Bootstrap choose the v2 runtime without
// changing YAML Agent definitions or the HTTP chat contract.
type Factory struct {
	logger         *zap.Logger
	sensitiveTerms []string
	router         ports.ToolRouter
	sessions       session.Service
	sessionCounter atomic.Uint64
}

type FactoryOption func(*Factory)

func WithLogger(logger *zap.Logger) FactoryOption {
	return func(factory *Factory) {
		if logger != nil {
			factory.logger = logger
		}
	}
}

func WithSensitiveTerms(terms []string) FactoryOption {
	return func(factory *Factory) { factory.sensitiveTerms = normalizeSensitiveTerms(terms) }
}

func NewFactory(options ...FactoryOption) *Factory {
	factory := &Factory{logger: zap.NewNop(), sessions: session.InMemoryService()}
	for _, option := range options {
		if option != nil {
			option(factory)
		}
	}
	return factory
}

func (f *Factory) UseToolRouter(router ports.ToolRouter) { f.router = router }

// Agent is the Armory-port view of an ADK v2 Agent. terminalAuthors keeps the
// HTTP streaming contract independent from intermediate workflow output: only
// terminal agent text is safe for a Draw.io client to concatenate.
type Agent struct {
	adk             adkagent.Agent
	terminalAuthors map[string]struct{}
}

func (a *Agent) Name() string {
	if a == nil || a.adk == nil {
		return ""
	}
	return a.adk.Name()
}

func (a *Agent) ADK() adkagent.Agent {
	if a == nil {
		return nil
	}
	return a.adk
}

func (f *Factory) NewLLMAgent(_ context.Context, config model.AgentConfig, chatModel ports.ChatModel) (ports.Agent, error) {
	if strings.TrimSpace(config.Name) == "" {
		return nil, fmt.Errorf("agent name is required")
	}
	if chatModel == nil {
		return nil, fmt.Errorf("agent %q requires a chat model", config.Name)
	}
	tools, err := f.toolsFor(chatModel)
	if err != nil {
		return nil, err
	}
	agent, err := llmagent.New(llmagent.Config{
		Name:        config.Name,
		Description: config.Description,
		Instruction: config.Instruction,
		OutputKey:   config.OutputKey,
		Model:       NewPortLLM(config.Name, chatModel),
		Tools:       tools,
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK v2 LlmAgent %q: %w", config.Name, err)
	}
	return &Agent{adk: agent, terminalAuthors: authorSet(config.Name)}, nil
}

func (f *Factory) NewLoopAgent(_ context.Context, config model.AgentWorkflowConfig, subAgents []ports.Agent) (ports.Agent, error) {
	children, err := unwrapAgents(subAgents)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.Name) == "" {
		return nil, fmt.Errorf("loop agent name is required")
	}
	if config.MaxIterations < 0 {
		return nil, fmt.Errorf("loop agent %q max iterations cannot be negative", config.Name)
	}
	agent, err := loopagent.New(loopagent.Config{
		MaxIterations: uint(config.MaxIterations),
		AgentConfig:   adkagent.Config{Name: config.Name, Description: config.Description, SubAgents: children},
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK v2 LoopAgent %q: %w", config.Name, err)
	}
	return &Agent{adk: agent, terminalAuthors: terminalAuthorsForSequential(subAgents)}, nil
}

func (f *Factory) NewParallelAgent(_ context.Context, config model.AgentWorkflowConfig, subAgents []ports.Agent) (ports.Agent, error) {
	children, err := unwrapAgents(subAgents)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.Name) == "" {
		return nil, fmt.Errorf("parallel agent name is required")
	}
	agent, err := parallelagent.New(parallelagent.Config{AgentConfig: adkagent.Config{Name: config.Name, Description: config.Description, SubAgents: children}})
	if err != nil {
		return nil, fmt.Errorf("create ADK v2 ParallelAgent %q: %w", config.Name, err)
	}
	return &Agent{adk: agent, terminalAuthors: terminalAuthorsForParallel(subAgents)}, nil
}

func (f *Factory) NewSequentialAgent(_ context.Context, config model.AgentWorkflowConfig, subAgents []ports.Agent) (ports.Agent, error) {
	children, err := unwrapAgents(subAgents)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(config.Name) == "" {
		return nil, fmt.Errorf("sequential agent name is required")
	}
	agent, err := sequentialagent.New(sequentialagent.Config{AgentConfig: adkagent.Config{Name: config.Name, Description: config.Description, SubAgents: children}})
	if err != nil {
		return nil, fmt.Errorf("create ADK v2 SequentialAgent %q: %w", config.Name, err)
	}
	return &Agent{adk: agent, terminalAuthors: terminalAuthorsForSequential(subAgents)}, nil
}

func (f *Factory) NewRunner(_ context.Context, appName string, agent ports.Agent, pluginNames []string) (model.Runner, error) {
	if strings.TrimSpace(appName) == "" {
		return nil, fmt.Errorf("app name is required")
	}
	wrapped, ok := agent.(*Agent)
	if !ok || wrapped.ADK() == nil {
		return nil, fmt.Errorf("ADK v2 runner requires an ADK v2 agent, got %T", agent)
	}
	plugins, err := f.resolvePlugins(pluginNames)
	if err != nil {
		return nil, err
	}
	service := f.sessions
	if service == nil {
		return nil, fmt.Errorf("ADK v2 session service is required")
	}
	runner, err := adkrunner.New(adkrunner.Config{
		AppName: appName, Agent: wrapped.ADK(), SessionService: service,
		PluginConfig: adkrunner.PluginConfig{Plugins: plugins},
	})
	if err != nil {
		return nil, fmt.Errorf("create ADK v2 runner: %w", err)
	}
	return &Runner{appName: appName, runner: runner, sessions: service, counter: &f.sessionCounter, streamAuthors: cloneAuthorSet(wrapped.terminalAuthors)}, nil
}

// CompileWorkflow implements ports.WorkflowCompiler. References are resolved
// only from the Armory-built Agent map, so a YAML rule cannot instantiate an
// arbitrary runtime object by name.
func (f *Factory) CompileWorkflow(_ context.Context, definition workflow.Definition, agents map[string]ports.Agent) (ports.Agent, error) {
	bindings := make(map[string]adkagent.Agent, len(agents))
	for name, candidate := range agents {
		wrapped, ok := candidate.(*Agent)
		if !ok || wrapped.ADK() == nil {
			continue
		}
		bindings[name] = wrapped.ADK()
	}
	compiled, err := NewCompiler(Bindings{Agents: bindings}).Compile(definition)
	if err != nil {
		return nil, err
	}
	return &Agent{adk: compiled, terminalAuthors: terminalAuthorsForWorkflow(definition.Root)}, nil
}

// CompileRunner compiles one immutable, published rule tree and makes it
// executable with this factory's shared ADK session service. It is used by
// the Run-level router; it never accepts arbitrary agent references because
// callers pass only the Armory-assembled bindings.
func (f *Factory) CompileRunner(ctx context.Context, appName string, definition workflow.Definition, agents map[string]ports.Agent, pluginNames []string) (model.Runner, error) {
	compiled, err := f.CompileWorkflow(ctx, definition, agents)
	if err != nil {
		return nil, err
	}
	return f.NewRunner(ctx, appName, compiled, pluginNames)
}

type Runner struct {
	appName       string
	runner        *adkrunner.Runner
	sessions      session.Service
	counter       *atomic.Uint64
	streamAuthors map[string]struct{}
}

func (r *Runner) CreateSession(userID string) (string, error) {
	if r == nil || r.sessions == nil || strings.TrimSpace(userID) == "" {
		return "", fmt.Errorf("user id is required")
	}
	sessionID := fmt.Sprintf("%s:%s:%d", r.appName, userID, r.counter.Add(1))
	_, err := r.sessions.Create(context.Background(), &session.CreateRequest{AppName: r.appName, UserID: userID, SessionID: sessionID})
	if err != nil {
		return "", fmt.Errorf("create ADK v2 session: %w", err)
	}
	return sessionID, nil
}

func (r *Runner) Run(userID, sessionID string, content model.ChatContent) ([]string, error) {
	if err := validateRunInput(userID, sessionID, content); err != nil {
		return nil, err
	}
	var outputs []string
	for event, err := range r.runner.Run(context.Background(), userID, sessionID, chatContent(content), adkagent.RunConfig{}) {
		if err != nil {
			return nil, err
		}
		if text := eventText(event); text != "" {
			outputs = append(outputs, text)
		}
	}
	if len(outputs) == 0 {
		return nil, nil
	}
	// The legacy HTTP contract expects one final answer. Workflow agents may
	// emit analysis/draft events before the reviewer output, so retain the last.
	output, err := normalizeDrawIOOutput(outputs[len(outputs)-1])
	if err != nil {
		return nil, err
	}
	return []string{output}, nil
}

func (r *Runner) Stream(ctx context.Context, userID, sessionID string, content model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string, 8)
	errs := make(chan error, 1)
	go func() {
		defer close(outputs)
		defer close(errs)
		if err := validateRunInput(userID, sessionID, content); err != nil {
			errs <- err
			return
		}
		var terminalOutput strings.Builder
		for event, err := range r.runner.Run(ctx, userID, sessionID, chatContent(content), adkagent.RunConfig{StreamingMode: adkagent.StreamingModeSSE}) {
			if err != nil {
				errs <- err
				return
			}
			if event == nil || event.LLMResponse.Partial || event.LLMResponse.Content == nil || !r.isTerminalStreamEvent(event) {
				continue
			}
			if text := contentText(event.LLMResponse.Content); text != "" {
				terminalOutput.WriteString(text)
			}
		}
		if terminalOutput.Len() == 0 {
			return
		}
		output, err := normalizeDrawIOOutput(terminalOutput.String())
		if err != nil {
			errs <- err
			return
		}
		select {
		case outputs <- output:
		case <-ctx.Done():
			errs <- ctx.Err()
		}
	}()
	return outputs, errs
}

func (r *Runner) isTerminalStreamEvent(event *session.Event) bool {
	if len(r.streamAuthors) == 0 {
		return true
	}
	_, ok := r.streamAuthors[event.Author]
	return ok
}

func (f *Factory) toolsFor(chatModel ports.ChatModel) ([]tool.Tool, error) {
	if len(chatModel.Tools()) == 0 {
		return nil, nil
	}
	if f.router == nil {
		return nil, fmt.Errorf("ADK v2 tools require a configured tool router")
	}
	tools := make([]tool.Tool, 0, len(chatModel.Tools()))
	for _, declared := range chatModel.Tools() {
		name := strings.TrimSpace(declared.Name())
		if name == "" {
			return nil, fmt.Errorf("ADK v2 tool name is required")
		}
		description := ""
		if descriptor, ok := declared.(ports.ToolDescriptor); ok {
			description = descriptor.Description()
		}
		adapted, err := functiontool.New[map[string]any, map[string]any](functiontool.Config{Name: name, Description: description}, func(ctx adkagent.Context, arguments map[string]any) (map[string]any, error) {
			raw, err := json.Marshal(arguments)
			if err != nil {
				return nil, err
			}
			result, err := f.router.CallTool(ctx, name, string(raw))
			if err != nil {
				return nil, err
			}
			var decoded any
			if err := json.Unmarshal([]byte(result), &decoded); err != nil {
				return map[string]any{"output": result}, nil
			}
			if values, ok := decoded.(map[string]any); ok {
				return values, nil
			}
			return map[string]any{"output": decoded}, nil
		})
		if err != nil {
			return nil, fmt.Errorf("adapt tool %q for ADK v2: %w", name, err)
		}
		tools = append(tools, adapted)
	}
	return tools, nil
}

func (f *Factory) resolvePlugins(names []string) ([]*plugin.Plugin, error) {
	if len(names) == 0 {
		return nil, nil
	}
	requested := make(map[string]struct{}, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			requested[name] = struct{}{}
		}
	}
	for name := range requested {
		switch name {
		case "myTestPlugin", "myLogPlugin", "auditPlugin", "sensitiveWordPlugin":
		default:
			return nil, fmt.Errorf("ADK v2 runner plugin %q is not registered", name)
		}
	}
	plugins := make([]*plugin.Plugin, 0, 3)
	if _, wantsAudit := requested["auditPlugin"]; wantsAudit {
		created, err := NewPolicyPlugins(f.logger, nil)
		if err != nil {
			return nil, err
		}
		plugins = append(plugins, created[0])
	}
	if _, wantsSensitive := requested["sensitiveWordPlugin"]; wantsSensitive {
		created, err := NewPolicyPlugins(f.logger, f.sensitiveTerms)
		if err != nil {
			return nil, err
		}
		plugins = append(plugins, created[1])
	}
	if _, wantsLegacyLog := requested["myTestPlugin"]; wantsLegacyLog {
		created, err := NewPolicyPlugins(f.logger, nil)
		if err != nil {
			return nil, err
		}
		plugins = append(plugins, created[0])
	}
	return plugins, nil
}

func authorSet(names ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(names))
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			result[name] = struct{}{}
		}
	}
	return result
}

func cloneAuthorSet(source map[string]struct{}) map[string]struct{} {
	if len(source) == 0 {
		return nil
	}
	result := make(map[string]struct{}, len(source))
	for name := range source {
		result[name] = struct{}{}
	}
	return result
}

func terminalAuthorsForSequential(agents []ports.Agent) map[string]struct{} {
	if len(agents) == 0 {
		return nil
	}
	if wrapped, ok := agents[len(agents)-1].(*Agent); ok {
		return cloneAuthorSet(wrapped.terminalAuthors)
	}
	return authorSet(agents[len(agents)-1].Name())
}

func terminalAuthorsForParallel(agents []ports.Agent) map[string]struct{} {
	result := make(map[string]struct{})
	for _, agent := range agents {
		if wrapped, ok := agent.(*Agent); ok {
			for name := range wrapped.terminalAuthors {
				result[name] = struct{}{}
			}
			continue
		}
		for name := range authorSet(agent.Name()) {
			result[name] = struct{}{}
		}
	}
	return result
}

func terminalAuthorsForWorkflow(node workflow.Node) map[string]struct{} {
	if node == nil {
		return nil
	}
	if reference, ok := node.(workflow.ReferenceNode); ok {
		// The compiler's rule-node proxy can be the event author, while a real
		// LlmAgent usually uses the bound agent name. Accept both identities.
		return authorSet(reference.ID(), reference.Reference())
	}
	if loop, ok := node.(workflow.LoopRule); ok {
		return terminalAuthorsForWorkflow(loop.Body())
	}
	if composite, ok := node.(workflow.Composite); ok {
		children := composite.Children()
		switch composite.Composition() {
		case workflow.CompositionSequential:
			if len(children) == 0 {
				return nil
			}
			return terminalAuthorsForWorkflow(children[len(children)-1])
		case workflow.CompositionParallel:
			result := make(map[string]struct{})
			for _, child := range children {
				for author := range terminalAuthorsForWorkflow(child) {
					result[author] = struct{}{}
				}
			}
			return result
		}
	}
	return authorSet(node.ID())
}

func unwrapAgents(agents []ports.Agent) ([]adkagent.Agent, error) {
	result := make([]adkagent.Agent, 0, len(agents))
	seenNames := make(map[string]int, len(agents))
	for _, agent := range agents {
		wrapped, ok := agent.(*Agent)
		if !ok || wrapped.ADK() == nil {
			return nil, fmt.Errorf("ADK v2 workflow requires ADK v2 sub-agent, got %T", agent)
		}
		target := wrapped.ADK()
		seenNames[target.Name()]++
		if seenNames[target.Name()] > 1 {
			// Declarative workflows may deliberately reuse a configured agent
			// (two parallel drafting candidates). ADK requires a unique agent
			// tree node, so wrap repeated references without cloning model state.
			name := fmt.Sprintf("%s_%d", target.Name(), seenNames[target.Name()])
			proxy, err := adkagent.New(adkagent.Config{
				Name:        name,
				Description: target.Description(),
				Run: func(ctx adkagent.InvocationContext) iter.Seq2[*session.Event, error] {
					return target.Run(ctx)
				},
			})
			if err != nil {
				return nil, fmt.Errorf("create repeated ADK v2 agent proxy %q: %w", name, err)
			}
			target = proxy
		}
		result = append(result, target)
	}
	return result, nil
}

func validateRunInput(userID, sessionID string, content model.ChatContent) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("user id and session id are required")
	}
	if len(content.Texts) == 0 {
		return fmt.Errorf("ADK v2 runner currently requires text chat content")
	}
	return nil
}

func chatContent(content model.ChatContent) *genai.Content {
	parts := make([]*genai.Part, 0, len(content.Texts))
	for _, text := range content.Texts {
		if text.Message != "" {
			parts = append(parts, &genai.Part{Text: text.Message})
		}
	}
	return &genai.Content{Role: genai.RoleUser, Parts: parts}
}

func eventText(event *session.Event) string {
	if event == nil || event.LLMResponse.Content == nil || event.LLMResponse.Partial {
		return ""
	}
	return contentText(event.LLMResponse.Content)
}
