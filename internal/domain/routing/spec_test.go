package routing

import (
	"strings"
	"testing"

	"drawpilot/internal/domain/workflow"
)

func TestWorkflowSpecBuildsConstrainedCompositeDefinition(t *testing.T) {
	spec := WorkflowSpec{Root: WorkflowNodeSpec{
		Type: "sequential", ID: "root", Children: []WorkflowNodeSpec{
			{Type: "agent", ID: "analyse", AgentRef: "analyst"},
			{Type: "parallel", ID: "drafts", Children: []WorkflowNodeSpec{
				{Type: "agent", ID: "draft-a", AgentRef: "drawer"},
				{Type: "agent", ID: "draft-b", AgentRef: "drawer"},
			}},
			{Type: "loop", ID: "review", MaxIterations: 2, Body: &WorkflowNodeSpec{
				Type: "agent", ID: "review-once", AgentRef: "reviewer",
			}},
		},
	}}

	definition, err := spec.ToDefinition("dynamic/run-1", "v1", DynamicPolicy{
		AllowedAgentRefs:  []string{"analyst", "drawer", "reviewer"},
		MaxDepth:          4,
		MaxNodes:          8,
		MaxParallelism:    3,
		MaxLoopIterations: 3,
	})
	if err != nil {
		t.Fatalf("ToDefinition() error = %v", err)
	}
	if definition.ID != "dynamic/run-1" || definition.Version != "v1" || definition.Digest == "" {
		t.Fatalf("definition = %#v", definition)
	}
	root, ok := definition.Root.(workflow.Composite)
	if !ok || root.Composition() != workflow.CompositionSequential || len(root.Children()) != 3 {
		t.Fatalf("root = %#v, want sequential with three children", definition.Root)
	}
	loop, ok := root.Children()[2].(workflow.LoopRule)
	if !ok || !loop.IsStatic() || loop.MaxIterations() != 2 {
		t.Fatalf("loop = %#v, want bounded static loop", root.Children()[2])
	}
}

func TestWorkflowSpecRejectsForbiddenNodeAndUnsafeBudgets(t *testing.T) {
	policy := DynamicPolicy{AllowedAgentRefs: []string{"drawer"}, MaxDepth: 4, MaxNodes: 8, MaxParallelism: 3, MaxLoopIterations: 3}
	cases := []struct {
		name string
		spec WorkflowSpec
		want string
	}{
		{
			name: "forbidden tool node",
			spec: WorkflowSpec{Root: WorkflowNodeSpec{Type: "tool", ID: "search", AgentRef: "drawer"}},
			want: "unsupported type",
		},
		{
			name: "agent outside allow list",
			spec: WorkflowSpec{Root: WorkflowNodeSpec{Type: "agent", ID: "untrusted", AgentRef: "untrusted"}},
			want: "not allowed",
		},
		{
			name: "parallelism above budget",
			spec: WorkflowSpec{Root: WorkflowNodeSpec{Type: "parallel", ID: "parallel", Children: []WorkflowNodeSpec{
				{Type: "agent", ID: "a", AgentRef: "drawer"},
				{Type: "agent", ID: "b", AgentRef: "drawer"},
				{Type: "agent", ID: "c", AgentRef: "drawer"},
				{Type: "agent", ID: "d", AgentRef: "drawer"},
			}}},
			want: "parallelism",
		},
		{
			name: "loop above budget",
			spec: WorkflowSpec{Root: WorkflowNodeSpec{Type: "loop", ID: "loop", MaxIterations: 4, Body: &WorkflowNodeSpec{Type: "agent", ID: "a", AgentRef: "drawer"}}},
			want: "max_iterations",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := test.spec.ToDefinition("dynamic/run-2", "v1", policy)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("ToDefinition() error = %v, want containing %q", err, test.want)
			}
		})
	}
}

func TestWorkflowSpecRejectsDuplicateIDsAndExcessiveDepth(t *testing.T) {
	policy := DynamicPolicy{AllowedAgentRefs: []string{"drawer"}, MaxDepth: 2, MaxNodes: 8, MaxParallelism: 3, MaxLoopIterations: 3}
	duplicate := WorkflowSpec{Root: WorkflowNodeSpec{Type: "sequential", ID: "same", Children: []WorkflowNodeSpec{
		{Type: "agent", ID: "same", AgentRef: "drawer"},
	}}}
	if _, err := duplicate.ToDefinition("dynamic/run-3", "v1", policy); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate error = %v", err)
	}

	deep := WorkflowSpec{Root: WorkflowNodeSpec{Type: "sequential", ID: "root", Children: []WorkflowNodeSpec{
		{Type: "sequential", ID: "inner", Children: []WorkflowNodeSpec{
			{Type: "agent", ID: "leaf", AgentRef: "drawer"},
		}},
	}}}
	if _, err := deep.ToDefinition("dynamic/run-4", "v1", policy); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("depth error = %v", err)
	}
}
