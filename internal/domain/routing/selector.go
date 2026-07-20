package routing

import (
	"fmt"
	"math"
	"strings"
)

type selector struct {
	minimumConfidence float64
}

func NewSelector(minimumConfidence float64) Selector {
	if math.IsNaN(minimumConfidence) || math.IsInf(minimumConfidence, 0) {
		minimumConfidence = 1
	}
	if minimumConfidence < 0 {
		minimumConfidence = 0
	}
	if minimumConfidence > 1 {
		minimumConfidence = 1
	}
	return selector{minimumConfidence: minimumConfidence}
}

func (s selector) Select(assessment Assessment, candidates []Candidate, fallback WorkflowRef) (Binding, error) {
	if err := validateWorkflowRef(fallback); err != nil {
		return Binding{}, fmt.Errorf("fallback %w", err)
	}
	if !validConfidence(assessment.Confidence) || assessment.Confidence < s.minimumConfidence || assessment.Intent == IntentUnknown {
		return fallbackBinding(assessment.Intent, fallback), nil
	}

	var selected *Candidate
	for index := range candidates {
		candidate := candidates[index]
		if !candidate.Enabled || candidate.Intent != assessment.Intent || validateWorkflowRef(candidate.Workflow) != nil {
			continue
		}
		if selected == nil || betterCandidate(candidate, *selected) {
			copy := candidate
			selected = &copy
		}
	}
	if selected == nil {
		return fallbackBinding(assessment.Intent, fallback), nil
	}
	source := strings.TrimSpace(assessment.Source)
	if source == "" {
		source = "policy"
	}
	return Binding{Workflow: selected.Workflow, Intent: assessment.Intent, SelectionSource: source}, nil
}

func fallbackBinding(intent Intent, fallback WorkflowRef) Binding {
	return Binding{Workflow: fallback, Intent: intent, SelectionSource: "fallback"}
}

func validateWorkflowRef(ref WorkflowRef) error {
	if strings.TrimSpace(ref.ID) == "" || strings.TrimSpace(ref.Version) == "" || strings.TrimSpace(ref.Executor) == "" {
		return ErrInvalidWorkflowRef
	}
	return nil
}

func validConfidence(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

func betterCandidate(candidate, current Candidate) bool {
	if candidate.Priority != current.Priority {
		return candidate.Priority > current.Priority
	}
	if candidate.Workflow.ID != current.Workflow.ID {
		return candidate.Workflow.ID < current.Workflow.ID
	}
	if candidate.Workflow.Version != current.Workflow.Version {
		return candidate.Workflow.Version < current.Workflow.Version
	}
	return candidate.Workflow.Executor < current.Workflow.Executor
}
