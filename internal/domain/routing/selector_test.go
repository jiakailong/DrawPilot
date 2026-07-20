package routing

import "testing"

func TestSelectorChoosesHighestPriorityCandidateForConfidentIntent(t *testing.T) {
	selector := NewSelector(0.80)
	got, err := selector.Select(
		Assessment{Intent: IntentComplexGenerate, Confidence: 0.95, Source: "keyword"},
		[]Candidate{
			{Intent: IntentComplexGenerate, Workflow: WorkflowRef{ID: "drawpilot-plan", Version: "v1", Executor: "plan_execute_replan"}, Priority: 20, Enabled: true},
			{Intent: IntentComplexGenerate, Workflow: WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"}, Priority: 10, Enabled: true},
		},
		WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"},
	)
	if err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	if got.Workflow.ID != "drawpilot-plan" || got.SelectionSource != "keyword" {
		t.Fatalf("binding = %+v, want drawpilot-plan selected by keyword", got)
	}
}

func TestSelectorFallsBackForLowConfidenceOrDisabledTarget(t *testing.T) {
	selector := NewSelector(0.80)
	fallback := WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"}
	got, err := selector.Select(
		Assessment{Intent: IntentCanvasEdit, Confidence: 0.30, Source: "llm"},
		[]Candidate{{Intent: IntentCanvasEdit, Workflow: WorkflowRef{ID: "drawpilot-react", Version: "v1", Executor: "react"}, Priority: 100, Enabled: false}},
		fallback,
	)
	if err != nil {
		t.Fatalf("Select() error = %v", err)
	}
	if got.Workflow != fallback || got.SelectionSource != "fallback" {
		t.Fatalf("binding = %+v, want fallback %+v", got, fallback)
	}
}

func TestSelectorRejectsInvalidFallback(t *testing.T) {
	_, err := NewSelector(0.80).Select(Assessment{Intent: IntentUnknown}, nil, WorkflowRef{})
	if err == nil {
		t.Fatal("Select() error = nil, want invalid fallback error")
	}
}
