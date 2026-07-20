package config

import (
	"fmt"
	"strings"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/workflow"
)

const (
	executorADKv2               = "adk_v2"
	executorReAct               = "react"
	executorPlanExecuteReplan   = "plan_execute_replan"
	reactWorkflowID             = "drawpilot-react"
	complexWorkflowID           = "drawpilot-plan-execute-replan"
	defaultWorkflowRouteVersion = "v1"
)

func normalizeWorkflowRoutingDefaults(table *model.AiAgentConfigTable) {
	if table == nil {
		return
	}
	policy := &table.Module.DynamicWorkflow
	if policy.MaxDepth == 0 {
		policy.MaxDepth = 4
	}
	if policy.MaxNodes == 0 {
		policy.MaxNodes = 8
	}
	if policy.MaxParallelism == 0 {
		policy.MaxParallelism = 3
	}
	if policy.MaxLoopIterations == 0 {
		policy.MaxLoopIterations = 3
	}
}

func validateWorkflowRouting(prefix string, table model.AiAgentConfigTable) error {
	for index, route := range table.Module.WorkflowRouting {
		field := fmt.Sprintf("%s: module.workflow-routing[%d]", prefix, index)
		intent := strings.TrimSpace(route.Intent)
		if !knownRouteIntent(intent) {
			return fmt.Errorf("%s.intent is invalid: %q", field, route.Intent)
		}
		if strings.TrimSpace(route.WorkflowID) == "" || strings.TrimSpace(route.WorkflowVersion) == "" || strings.TrimSpace(route.Executor) == "" {
			return fmt.Errorf("%s requires intent, workflow-id, workflow-version, and executor", field)
		}
		if route.Priority < 0 {
			return fmt.Errorf("%s.priority must be non-negative", field)
		}
		if err := validateRouteTarget(route, table.Module.WorkflowDefinitions); err != nil {
			return fmt.Errorf("%s workflow route: %w", field, err)
		}
	}
	return validateDynamicWorkflowPolicy(prefix, table)
}

func knownRouteIntent(intent string) bool {
	switch intent {
	case "canvas_edit", "simple_generate", "complex_generate", "research_generate":
		return true
	default:
		return false
	}
}

func validateRouteTarget(route model.WorkflowRouteConfig, definitions []workflow.Definition) error {
	switch strings.TrimSpace(route.Executor) {
	case executorADKv2:
		if !route.Enabled {
			return nil
		}
		if !workflowDefinitionExists(definitions, route.WorkflowID, route.WorkflowVersion) {
			return fmt.Errorf("ADK v2 target %q version %q is not a published workflow definition", route.WorkflowID, route.WorkflowVersion)
		}
	case executorReAct:
		if route.WorkflowID != reactWorkflowID || route.WorkflowVersion != defaultWorkflowRouteVersion {
			return fmt.Errorf("ReAct target must be %s:%s", reactWorkflowID, defaultWorkflowRouteVersion)
		}
	case executorPlanExecuteReplan:
		if route.WorkflowID != complexWorkflowID || route.WorkflowVersion != defaultWorkflowRouteVersion {
			return fmt.Errorf("Plan-Execute-Replan target must be %s:%s", complexWorkflowID, defaultWorkflowRouteVersion)
		}
	default:
		return fmt.Errorf("executor %q is unsupported", route.Executor)
	}
	return nil
}

func workflowDefinitionExists(definitions []workflow.Definition, id, version string) bool {
	for _, definition := range definitions {
		if definition.ID == strings.TrimSpace(id) && definition.Version == strings.TrimSpace(version) {
			return true
		}
	}
	return false
}

func validateDynamicWorkflowPolicy(prefix string, table model.AiAgentConfigTable) error {
	policy := table.Module.DynamicWorkflow
	if !policy.Enabled {
		return nil
	}
	if len(policy.AllowedAgentRefs) == 0 {
		return fmt.Errorf("%s: module.dynamic-workflow.allowed-agent-refs is required when enabled", prefix)
	}
	if policy.MaxDepth < 1 || policy.MaxDepth > 4 {
		return fmt.Errorf("%s: module.dynamic-workflow.max-depth must be between 1 and 4", prefix)
	}
	if policy.MaxNodes < 1 || policy.MaxNodes > 8 {
		return fmt.Errorf("%s: module.dynamic-workflow.max-nodes must be between 1 and 8", prefix)
	}
	if policy.MaxParallelism < 1 || policy.MaxParallelism > 3 {
		return fmt.Errorf("%s: module.dynamic-workflow.max-parallelism must be between 1 and 3", prefix)
	}
	if policy.MaxLoopIterations < 1 || policy.MaxLoopIterations > 3 {
		return fmt.Errorf("%s: module.dynamic-workflow.max-loop-iterations must be between 1 and 3", prefix)
	}
	configuredAgents := make(map[string]struct{}, len(table.Module.Agents))
	for _, agent := range table.Module.Agents {
		configuredAgents[strings.TrimSpace(agent.Name)] = struct{}{}
	}
	seen := make(map[string]struct{}, len(policy.AllowedAgentRefs))
	for _, raw := range policy.AllowedAgentRefs {
		name := strings.TrimSpace(raw)
		if name == "" {
			return fmt.Errorf("%s: module.dynamic-workflow.allowed-agent-refs cannot contain an empty value", prefix)
		}
		if _, duplicate := seen[name]; duplicate {
			return fmt.Errorf("%s: module.dynamic-workflow.allowed-agent-refs contains duplicate %q", prefix, name)
		}
		if _, configured := configuredAgents[name]; !configured {
			return fmt.Errorf("%s: module.dynamic-workflow.allowed-agent-ref %q is not configured", prefix, name)
		}
		seen[name] = struct{}{}
	}
	return nil
}
