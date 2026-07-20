package armory

import (
	"context"
	"fmt"
	"sync"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
	"drawpilot/internal/domain/workflow"
)

type RunnerNode struct {
	runnerFactory    ports.RunnerFactory
	registry         ports.AgentRegistry
	workflowCompiler ports.WorkflowCompiler
}

func NewRunnerNode(runnerFactory ports.RunnerFactory, registry ports.AgentRegistry, workflowCompiler ports.WorkflowCompiler) RunnerNode {
	return RunnerNode{runnerFactory: runnerFactory, registry: registry, workflowCompiler: workflowCompiler}
}

func (n RunnerNode) Apply(ctx context.Context, command model.ArmoryCommand, dynamic *DynamicContext) (model.RegisteredAgent, error) {
	runnerConfig := command.Table.Module.Runner
	var agent ports.Agent
	var defaultDefinition *workflow.Definition
	if runnerConfig.WorkflowDefinitionID != "" && n.workflowCompiler != nil {
		definition, found := findWorkflowDefinition(command.Table.Module.WorkflowDefinitions, runnerConfig.WorkflowDefinitionID, runnerConfig.WorkflowVersion)
		if !found {
			return model.RegisteredAgent{}, fmt.Errorf("runner workflow definition %q version %q not found", runnerConfig.WorkflowDefinitionID, runnerConfig.WorkflowVersion)
		}
		compiled, err := n.workflowCompiler.CompileWorkflow(ctx, definition, dynamic.Agents())
		if err != nil {
			return model.RegisteredAgent{}, fmt.Errorf("compile runner workflow %q: %w", definition.ID, err)
		}
		agent = compiled
		defaultDefinition = &definition
	} else {
		if runnerConfig.AgentName == "" {
			return model.RegisteredAgent{}, fmt.Errorf("runner.agent-name or runner.workflow-definition-id is required")
		}
		var ok bool
		agent, ok = dynamic.Agent(runnerConfig.AgentName)
		if !ok {
			return model.RegisteredAgent{}, fmt.Errorf("runner agent %q not found", runnerConfig.AgentName)
		}
	}
	runner, err := n.runnerFactory.NewRunner(ctx, command.Table.AppName, agent, runnerConfig.PluginNameList)
	if err != nil {
		return model.RegisteredAgent{}, err
	}
	registered := model.RegisteredAgent{
		AppName:         command.Table.AppName,
		AgentID:         command.Table.Agent.AgentID,
		AgentName:       command.Table.Agent.AgentName,
		AgentDesc:       command.Table.Agent.AgentDesc,
		Runner:          runner,
		WorkflowRoutes:  append([]model.WorkflowRouteConfig(nil), command.Table.Module.WorkflowRouting...),
		DynamicWorkflow: cloneDynamicWorkflowConfig(command.Table.Module.DynamicWorkflow),
	}
	if defaultDefinition != nil {
		registered.DefaultWorkflow = routingWorkflowRef(*defaultDefinition, "adk_v2")
	}
	runtimes, err := n.buildWorkflowRuntimes(ctx, command, dynamic, runner, defaultDefinition)
	if err != nil {
		return model.RegisteredAgent{}, err
	}
	registered.WorkflowRuntimes = runtimes
	dynamicCompiler, err := n.buildDynamicWorkflowCompiler(command, dynamic)
	if err != nil {
		return model.RegisteredAgent{}, err
	}
	registered.DynamicWorkflowCompiler = dynamicCompiler
	if err := n.registry.Register(registered); err != nil {
		return model.RegisteredAgent{}, err
	}
	return registered, nil
}

func (n RunnerNode) buildDynamicWorkflowCompiler(command model.ArmoryCommand, dynamic *DynamicContext) (model.DynamicWorkflowCompiler, error) {
	if !command.Table.Module.DynamicWorkflow.Enabled {
		return nil, nil
	}
	runtimeFactory, supported := n.runnerFactory.(ports.WorkflowRuntimeFactory)
	if !supported {
		return nil, fmt.Errorf("dynamic workflow requires a runner factory with workflow compiler support")
	}
	if dynamic == nil {
		return nil, fmt.Errorf("dynamic workflow requires assembled agents")
	}
	return &dynamicWorkflowCompiler{
		factory:     runtimeFactory,
		appName:     command.Table.AppName,
		agents:      dynamic.Agents(),
		pluginNames: append([]string(nil), command.Table.Module.Runner.PluginNameList...),
	}, nil
}

type dynamicWorkflowCompiler struct {
	mu          sync.Mutex
	factory     ports.WorkflowRuntimeFactory
	appName     string
	agents      map[string]ports.Agent
	pluginNames []string
}

func (c *dynamicWorkflowCompiler) CompileDynamic(ctx context.Context, definition workflow.Definition) (model.Runner, error) {
	if c == nil || c.factory == nil {
		return nil, fmt.Errorf("dynamic workflow compiler is required")
	}
	// Some runtime compilers cache native graph metadata while compiling. Keep
	// that process serialized while every returned runner still shares the ADK
	// session service for the user's existing chat session.
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.factory.CompileRunner(ctx, c.appName, definition, cloneAgentBindings(c.agents), append([]string(nil), c.pluginNames...))
}

func cloneDynamicWorkflowConfig(config model.DynamicWorkflowConfig) model.DynamicWorkflowConfig {
	config.AllowedAgentRefs = append([]string(nil), config.AllowedAgentRefs...)
	return config
}

func cloneAgentBindings(source map[string]ports.Agent) map[string]ports.Agent {
	bindings := make(map[string]ports.Agent, len(source))
	for name, agent := range source {
		bindings[name] = agent
	}
	return bindings
}

func (n RunnerNode) buildWorkflowRuntimes(ctx context.Context, command model.ArmoryCommand, dynamic *DynamicContext, defaultRunner model.Runner, defaultDefinition *workflow.Definition) ([]model.WorkflowRuntime, error) {
	runtimeFactory, supported := n.runnerFactory.(ports.WorkflowRuntimeFactory)
	if !supported {
		for _, route := range command.Table.Module.WorkflowRouting {
			if !route.Enabled || route.Executor != "adk_v2" {
				continue
			}
			if defaultDefinition == nil || route.WorkflowID != defaultDefinition.ID || route.WorkflowVersion != defaultDefinition.Version {
				return nil, fmt.Errorf("enabled ADK v2 route %q version %q requires a workflow runtime compiler", route.WorkflowID, route.WorkflowVersion)
			}
		}
		return nil, nil
	}
	runtimes := make([]model.WorkflowRuntime, 0, len(command.Table.Module.WorkflowRouting)+1)
	seen := make(map[string]struct{}, len(command.Table.Module.WorkflowRouting))
	if defaultDefinition != nil {
		key := defaultDefinition.ID + ":" + defaultDefinition.Version
		seen[key] = struct{}{}
		runtimes = append(runtimes, model.WorkflowRuntime{Binding: routingWorkflowRef(*defaultDefinition, "adk_v2"), Runner: defaultRunner})
	}
	for _, route := range command.Table.Module.WorkflowRouting {
		if !route.Enabled || route.Executor != "adk_v2" {
			continue
		}
		definition, found := findWorkflowDefinition(command.Table.Module.WorkflowDefinitions, route.WorkflowID, route.WorkflowVersion)
		if !found {
			return nil, fmt.Errorf("routed workflow definition %q version %q not found", route.WorkflowID, route.WorkflowVersion)
		}
		key := definition.ID + ":" + definition.Version
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		runner := defaultRunner
		if defaultDefinition == nil || defaultDefinition.ID != definition.ID || defaultDefinition.Version != definition.Version {
			var err error
			runner, err = runtimeFactory.CompileRunner(ctx, command.Table.AppName, definition, dynamic.Agents(), command.Table.Module.Runner.PluginNameList)
			if err != nil {
				return nil, fmt.Errorf("compile routed workflow %q: %w", definition.ID, err)
			}
		}
		runtimes = append(runtimes, model.WorkflowRuntime{
			Binding: routingWorkflowRef(definition, route.Executor),
			Runner:  runner,
		})
	}
	return runtimes, nil
}

func routingWorkflowRef(definition workflow.Definition, executor string) routing.WorkflowRef {
	return routing.WorkflowRef{ID: definition.ID, Version: definition.Version, Digest: definition.Digest, Executor: executor}
}

func findWorkflowDefinition(definitions []workflow.Definition, id, version string) (workflow.Definition, bool) {
	for _, definition := range definitions {
		if definition.ID != id {
			continue
		}
		if version == "" || definition.Version == version {
			return definition, true
		}
	}
	return workflow.Definition{}, false
}
