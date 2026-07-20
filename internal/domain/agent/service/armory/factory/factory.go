package factory

import (
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/agent/service/armory"
	"drawpilot/internal/domain/agent/service/armory/workflow"
)

type DefaultFactory struct {
	root armory.Handler
}

func NewDefaultFactory(
	modelProvider ports.ModelProvider,
	mcpFactory ports.MCPToolFactory,
	skillFactory ports.SkillFactory,
	agentFactory ports.AgentFactory,
	runnerFactory ports.RunnerFactory,
	registry ports.AgentRegistry,
) *DefaultFactory {
	compiler, _ := agentFactory.(ports.WorkflowCompiler)
	runner := armory.NewRunnerNode(runnerFactory, registry, compiler)
	workflowNode := workflow.NewAgentWorkflowNode(agentFactory, runner)
	agent := armory.NewAgentNode(agentFactory, workflowNode)
	chatModel := armory.NewChatModelNode(modelProvider, mcpFactory, skillFactory, agent)
	api := armory.NewAiAPINode(modelProvider, chatModel)
	root := armory.NewRootNode(api)
	return &DefaultFactory{root: root}
}

func (f *DefaultFactory) ArmoryStrategyHandler() armory.Handler {
	return f.root
}
