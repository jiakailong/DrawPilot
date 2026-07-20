package armory

import (
	"sync"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
)

type DynamicContext struct {
	mu               sync.RWMutex
	ModelAPI         ports.ModelAPI
	ChatModel        ports.ChatModel
	agentGroup       map[string]ports.Agent
	currentStepIndex int
	currentWorkflow  *model.AgentWorkflowConfig
	values           map[string]any
}

func NewDynamicContext() *DynamicContext {
	return &DynamicContext{
		agentGroup: make(map[string]ports.Agent),
		values:     make(map[string]any),
	}
}

func (c *DynamicContext) AddAgent(agent ports.Agent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agentGroup[agent.Name()] = agent
}

func (c *DynamicContext) Agent(name string) (ports.Agent, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	agent, ok := c.agentGroup[name]
	return agent, ok
}

// Agents returns a shallow copy of the assembled agents. It is used only by
// an optional runtime compiler after all declarative agents/workflows are
// assembled; callers cannot mutate the Armory-owned map.
func (c *DynamicContext) Agents() map[string]ports.Agent {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make(map[string]ports.Agent, len(c.agentGroup))
	for name, agent := range c.agentGroup {
		result[name] = agent
	}
	return result
}

func (c *DynamicContext) QueryAgentList(names []string) []ports.Agent {
	c.mu.RLock()
	defer c.mu.RUnlock()
	agents := make([]ports.Agent, 0, len(names))
	for _, name := range names {
		if agent, ok := c.agentGroup[name]; ok {
			agents = append(agents, agent)
		}
	}
	return agents
}

func (c *DynamicContext) AddCurrentStepIndex() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.currentStepIndex++
}

func (c *DynamicContext) CurrentStepIndex() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.currentStepIndex
}

func (c *DynamicContext) SetCurrentWorkflow(workflow *model.AgentWorkflowConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.currentWorkflow = workflow
}

func (c *DynamicContext) CurrentWorkflow() *model.AgentWorkflowConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.currentWorkflow
}

func (c *DynamicContext) SetValue(key string, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values[key] = value
}

func (c *DynamicContext) Value(key string) (any, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	value, ok := c.values[key]
	return value, ok
}
