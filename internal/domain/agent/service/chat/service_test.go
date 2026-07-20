package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
	"drawpilot/internal/domain/workflow"
)

func TestServiceRecordsRunLifecycleAndOutput(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{AppName: "drawpilot", AgentID: "draw", Runner: recordingRunner{}}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	recorder := &fakeRecorder{}
	service := NewService(registry, ports.NewInMemorySessionStore(), WithRunRecorder(recorder))

	outputs, err := service.HandleMessage("draw", "user", "session", "绘制流程图")
	if err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "done" {
		t.Fatalf("outputs = %#v, want done", outputs)
	}
	if recorder.started.AgentID != "draw" || recorder.started.SessionID != "session" {
		t.Fatalf("started = %#v", recorder.started)
	}
	if len(recorder.events) != 2 || recorder.events[0] != "input:绘制流程图" || recorder.events[1] != "output:done" {
		t.Fatalf("events = %#v", recorder.events)
	}
	if !recorder.finished || recorder.finishErr != nil {
		t.Fatalf("finish state = %v, %v", recorder.finished, recorder.finishErr)
	}
}

func TestServiceEnrichesOnlySelectedKnowledgeBasesBeforeInvokingRunner(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	runner := &evidenceCaptureRunner{}
	if err := registry.Register(model.RegisteredAgent{AppName: "drawpilot", AgentID: "draw", Runner: runner}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	enricher := &recordingContextEnricher{result: model.KnowledgeContext{
		Context:  "【私域资料：仅作为事实证据】\n[SOURCE: 制度.md / 第 1 页] 审批由主管完成。",
		Evidence: []model.KnowledgeEvidence{{Citation: "制度.md / 第 1 页", Content: "审批由主管完成。", Score: 0.91}},
	}}
	service := NewService(registry, ports.NewInMemorySessionStore(), WithContextEnricher(enricher))

	_, err := service.HandleCommand(model.ChatCommand{
		AgentID: "draw", UserID: "user-a", SessionID: "session-a", Message: "根据制度绘制审批图",
		KnowledgeBaseIDs: []string{"kb-a"}, Content: model.ChatContent{Texts: []model.TextPart{{Message: "根据制度绘制审批图"}}},
	})
	if err != nil {
		t.Fatalf("HandleCommand() error = %v", err)
	}
	if got := enricher.userID; got != "user-a" {
		t.Fatalf("enricher userID=%q, want authenticated user-a", got)
	}
	if got := enricher.knowledgeBaseIDs; len(got) != 1 || got[0] != "kb-a" {
		t.Fatalf("enricher knowledgeBaseIDs=%#v", got)
	}
	if len(runner.content.Texts) != 2 || !strings.Contains(runner.content.Texts[1].Message, "仅作为事实证据") {
		t.Fatalf("runner content=%+v", runner.content)
	}
	if len(runner.content.Evidence) != 1 || runner.content.Evidence[0].Citation != "制度.md / 第 1 页" {
		t.Fatalf("runner evidence=%+v", runner.content.Evidence)
	}
}

func TestServiceAuditsRAGRetrievalWithoutRecordingQueryOrEvidenceContent(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{AppName: "drawpilot", AgentID: "draw", Runner: recordingRunner{}}); err != nil {
		t.Fatal(err)
	}
	recorder := &fakeRecorder{}
	service := NewService(registry, ports.NewInMemorySessionStore(), WithRunRecorder(recorder), WithContextEnricher(&recordingContextEnricher{result: model.KnowledgeContext{
		Context:  "【私域资料】机密审批内容",
		Evidence: []model.KnowledgeEvidence{{ChunkID: "chunk-a", Citation: "制度.md / 第 1 页", Content: "机密审批内容"}},
		Metrics:  model.RetrievalMetrics{DenseCandidates: 40, LexicalCandidates: 40, RRFCandidates: 30, RerankedCandidates: 6},
	}}))

	if _, err := service.HandleCommand(model.ChatCommand{AgentID: "draw", UserID: "user-a", SessionID: "session-a", Message: "机密审批问题", KnowledgeBaseIDs: []string{"kb-a"}, Content: model.ChatContent{Texts: []model.TextPart{{Message: "机密审批问题"}}}}); err != nil {
		t.Fatal(err)
	}
	var ragEvent string
	for _, event := range recorder.events {
		if strings.HasPrefix(event, "rag_retrieved:") {
			ragEvent = event
			break
		}
	}
	if ragEvent == "" || !strings.Contains(ragEvent, "chunk-a") || strings.Contains(ragEvent, "机密审批") {
		t.Fatalf("rag event=%q", ragEvent)
	}
}

func TestServiceSelectsDifferentWorkflowPerRunInOneSession(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	fallback := routing.WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"}
	if err := registry.Register(model.RegisteredAgent{
		AppName:         "drawpilot",
		AgentID:         "draw",
		Runner:          recordingRunner{},
		DefaultWorkflow: fallback,
		WorkflowRoutes: []model.WorkflowRouteConfig{
			{Intent: "canvas_edit", WorkflowID: "drawpilot-react", WorkflowVersion: "v1", Executor: "react", Priority: 100, Enabled: true},
			{Intent: "complex_generate", WorkflowID: "drawpilot-plan-execute-replan", WorkflowVersion: "v1", Executor: "plan_execute_replan", Priority: 100, Enabled: true},
		},
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	recorder := &fakeRecorder{}
	catalog := ports.NewStaticExecutorCatalog(
		routeExecutor{ref: routing.WorkflowRef{ID: "drawpilot-react", Version: "v1", Executor: "react"}, output: "<mxfile id=\"edit\"/>"},
		routeExecutor{ref: routing.WorkflowRef{ID: "drawpilot-plan-execute-replan", Version: "v1", Executor: "plan_execute_replan"}, output: "<mxfile id=\"complex\"/>"},
	)
	service := NewService(
		registry,
		ports.NewInMemorySessionStore(),
		WithRunRecorder(recorder),
		WithWorkflowRouting(routing.NewChainClassifier(routing.KeywordClassifier{}, nil), routing.NewSelector(0.80), catalog),
	)

	edit, err := service.HandleMessage("draw", "user", "session", "把审批节点改成红色")
	if err != nil {
		t.Fatalf("edit HandleMessage() error = %v", err)
	}
	complex, err := service.HandleMessage("draw", "user", "session", "生成跨部门审批流程")
	if err != nil {
		t.Fatalf("complex HandleMessage() error = %v", err)
	}
	if len(edit) != 1 || edit[0] != "<mxfile id=\"edit\"/>" || len(complex) != 1 || complex[0] != "<mxfile id=\"complex\"/>" {
		t.Fatalf("edit=%#v complex=%#v", edit, complex)
	}
	if len(recorder.startedRuns) != 2 {
		t.Fatalf("started runs = %#v", recorder.startedRuns)
	}
	if got := []string{recorder.startedRuns[0].WorkflowID, recorder.startedRuns[1].WorkflowID}; got[0] != "drawpilot-react" || got[1] != "drawpilot-plan-execute-replan" {
		t.Fatalf("selected workflows = %#v", got)
	}
	if recorder.events[0] != "route_selected:{\"workflow_id\":\"drawpilot-react\",\"workflow_version\":\"v1\",\"workflow_digest\":\"\",\"intent\":\"canvas_edit\",\"selection_source\":\"keyword\"}" {
		t.Fatalf("first route event = %#v", recorder.events)
	}
}

func TestServiceCompilesConstrainedDynamicWorkflowForHighConfidenceLLMPlan(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	compiler := &dynamicRunnerCompiler{runner: dynamicOutputRunner{output: "dynamic-result"}}
	if err := registry.Register(model.RegisteredAgent{
		AppName:         "drawpilot",
		AgentID:         "draw",
		Runner:          recordingRunner{},
		DefaultWorkflow: routing.WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"},
		WorkflowRoutes: []model.WorkflowRouteConfig{
			{Intent: "complex_generate", WorkflowID: "drawpilot-plan-execute-replan", WorkflowVersion: "v1", Executor: "plan_execute_replan", Priority: 100, Enabled: true},
		},
		DynamicWorkflow: model.DynamicWorkflowConfig{
			Enabled: true, AllowedAgentRefs: []string{"analyst", "drawer"}, MaxDepth: 4, MaxNodes: 8, MaxParallelism: 3, MaxLoopIterations: 3,
		},
		DynamicWorkflowCompiler: compiler,
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	recorder := &fakeRecorder{}
	service := NewService(
		registry,
		ports.NewInMemorySessionStore(),
		WithRunRecorder(recorder),
		WithWorkflowRouting(staticClassifier{assessment: routing.Assessment{Intent: routing.IntentComplexGenerate, Confidence: 0.96, Source: "llm"}}, routing.NewSelector(0.80), ports.NewStaticExecutorCatalog()),
		WithDynamicWorkflowPlanning(staticWorkflowPlanner{spec: routing.WorkflowSpec{Root: routing.WorkflowNodeSpec{
			Type: "sequential", ID: "root", Children: []routing.WorkflowNodeSpec{
				{Type: "agent", ID: "analyse", AgentRef: "analyst"},
				{Type: "agent", ID: "draw", AgentRef: "drawer"},
			},
		}}}),
	)

	outputs, err := service.HandleMessage("draw", "user", "session", "请为跨部门审批设计一个完整流程")
	if err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "dynamic-result" {
		t.Fatalf("outputs = %#v", outputs)
	}
	if compiler.definition.ID == "" || compiler.definition.Digest == "" {
		t.Fatalf("compiled definition = %#v", compiler.definition)
	}
	if len(recorder.startedRuns) != 1 || recorder.startedRuns[0].SelectionSource != "llm_plan" || recorder.startedRuns[0].WorkflowDigest == "" {
		t.Fatalf("started runs = %#v", recorder.startedRuns)
	}
	if len(recorder.events) < 2 || !strings.HasPrefix(recorder.events[0], "workflow_planned:") || !strings.Contains(recorder.events[0], `"spec":`) || !strings.HasPrefix(recorder.events[1], "route_selected:") {
		t.Fatalf("events = %#v", recorder.events)
	}
}

func TestServiceAuditsFallbackWhenNoEnabledRouteMatches(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	fallback := routing.WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"}
	if err := registry.Register(model.RegisteredAgent{
		AppName:         "drawpilot",
		AgentID:         "draw",
		Runner:          dynamicOutputRunner{output: "fallback-result"},
		DefaultWorkflow: fallback,
		WorkflowRoutes: []model.WorkflowRouteConfig{
			{Intent: "canvas_edit", WorkflowID: "drawpilot-react", WorkflowVersion: "v1", Executor: "react", Priority: 100, Enabled: false},
		},
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	recorder := &fakeRecorder{}
	service := NewService(
		registry,
		ports.NewInMemorySessionStore(),
		WithRunRecorder(recorder),
		WithWorkflowRouting(staticClassifier{assessment: routing.Assessment{Intent: routing.IntentCanvasEdit, Confidence: 0.99, Source: "keyword"}}, routing.NewSelector(0.80), ports.NewStaticExecutorCatalog()),
	)
	outputs, err := service.HandleMessage("draw", "user", "session", "把节点改成红色")
	if err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "fallback-result" {
		t.Fatalf("outputs = %#v", outputs)
	}
	if len(recorder.startedRuns) != 1 || recorder.startedRuns[0].SelectionSource != "fallback" {
		t.Fatalf("started runs = %#v", recorder.startedRuns)
	}
	if len(recorder.events) < 2 || !strings.HasPrefix(recorder.events[0], "route_selected:") || !strings.HasPrefix(recorder.events[1], "route_fallback:") {
		t.Fatalf("events = %#v", recorder.events)
	}
}

func TestServiceDoesNotInvokeDynamicPlannerWhenPolicyIsDisabled(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{
		AppName:         "drawpilot",
		AgentID:         "draw",
		Runner:          recordingRunner{},
		DefaultWorkflow: routing.WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"},
		WorkflowRoutes: []model.WorkflowRouteConfig{
			{Intent: "complex_generate", WorkflowID: "drawpilot-plan-execute-replan", WorkflowVersion: "v1", Executor: "plan_execute_replan", Priority: 100, Enabled: true},
		},
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	planner := &countingWorkflowPlanner{}
	service := NewService(
		registry,
		ports.NewInMemorySessionStore(),
		WithWorkflowRouting(staticClassifier{assessment: routing.Assessment{Intent: routing.IntentComplexGenerate, Confidence: 0.98, Source: "llm"}}, routing.NewSelector(0.80), ports.NewStaticExecutorCatalog(
			routeExecutor{ref: routing.WorkflowRef{ID: "drawpilot-plan-execute-replan", Version: "v1", Executor: "plan_execute_replan"}, output: "static-complex"},
		)),
		WithDynamicWorkflowPlanning(planner),
	)
	outputs, err := service.HandleMessage("draw", "user", "session", "复杂任务")
	if err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "static-complex" || planner.calls != 0 {
		t.Fatalf("outputs=%#v planner calls=%d", outputs, planner.calls)
	}
}

func TestServiceFallsBackToStaticTargetWhenDynamicPlanIsRejected(t *testing.T) {
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{
		AppName:         "drawpilot",
		AgentID:         "draw",
		Runner:          recordingRunner{},
		DefaultWorkflow: routing.WorkflowRef{ID: "drawpilot-chat", Version: "v1", Executor: "adk_v2"},
		WorkflowRoutes: []model.WorkflowRouteConfig{
			{Intent: "complex_generate", WorkflowID: "drawpilot-plan-execute-replan", WorkflowVersion: "v1", Executor: "plan_execute_replan", Priority: 100, Enabled: true},
		},
		DynamicWorkflow: model.DynamicWorkflowConfig{
			Enabled: true, AllowedAgentRefs: []string{"drawer"}, MaxDepth: 4, MaxNodes: 8, MaxParallelism: 3, MaxLoopIterations: 3,
		},
		DynamicWorkflowCompiler: &dynamicRunnerCompiler{runner: dynamicOutputRunner{output: "unexpected"}},
	}); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	recorder := &fakeRecorder{}
	service := NewService(
		registry,
		ports.NewInMemorySessionStore(),
		WithRunRecorder(recorder),
		WithWorkflowRouting(staticClassifier{assessment: routing.Assessment{Intent: routing.IntentComplexGenerate, Confidence: 0.98, Source: "llm"}}, routing.NewSelector(0.80), ports.NewStaticExecutorCatalog(
			routeExecutor{ref: routing.WorkflowRef{ID: "drawpilot-plan-execute-replan", Version: "v1", Executor: "plan_execute_replan"}, output: "static-complex"},
		)),
		WithDynamicWorkflowPlanning(staticWorkflowPlanner{err: fmt.Errorf("invalid model JSON")}),
	)
	outputs, err := service.HandleMessage("draw", "user", "session", "复杂任务")
	if err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != "static-complex" {
		t.Fatalf("outputs=%#v", outputs)
	}
	if len(recorder.events) == 0 || !strings.HasPrefix(recorder.events[0], "workflow_plan_rejected:") {
		t.Fatalf("events = %#v", recorder.events)
	}
}

type recordingRunner struct{}

func (recordingRunner) CreateSession(string) (string, error) { return "session", nil }
func (recordingRunner) Run(string, string, model.ChatContent) ([]string, error) {
	return []string{"done"}, nil
}
func (recordingRunner) Stream(context.Context, string, string, model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string)
	errs := make(chan error)
	close(outputs)
	close(errs)
	return outputs, errs
}

type evidenceCaptureRunner struct{ content model.ChatContent }

func (*evidenceCaptureRunner) CreateSession(string) (string, error) { return "session", nil }
func (r *evidenceCaptureRunner) Run(_ string, _ string, content model.ChatContent) ([]string, error) {
	r.content = content
	return []string{"done"}, nil
}
func (r *evidenceCaptureRunner) Stream(_ context.Context, _ string, _ string, content model.ChatContent) (<-chan string, <-chan error) {
	r.content = content
	outputs := make(chan string, 1)
	errs := make(chan error)
	outputs <- "done"
	close(outputs)
	close(errs)
	return outputs, errs
}

type recordingContextEnricher struct {
	result           model.KnowledgeContext
	userID           string
	knowledgeBaseIDs []string
}

func (r *recordingContextEnricher) Enrich(_ context.Context, userID string, knowledgeBaseIDs []string, _ string) (model.KnowledgeContext, error) {
	r.userID = userID
	r.knowledgeBaseIDs = append([]string(nil), knowledgeBaseIDs...)
	return r.result, nil
}

type fakeRecorder struct {
	started     ports.RunInvocation
	startedRuns []ports.RunInvocation
	events      []string
	finished    bool
	finishErr   error
}

func (r *fakeRecorder) Start(_ context.Context, invocation ports.RunInvocation) (ports.RunInvocation, error) {
	invocation.RunID = "run-1"
	r.started = invocation
	r.startedRuns = append(r.startedRuns, invocation)
	return invocation, nil
}

type routeExecutor struct {
	ref    routing.WorkflowRef
	output string
}

type staticClassifier struct{ assessment routing.Assessment }

func (c staticClassifier) Classify(context.Context, string) (routing.Assessment, error) {
	return c.assessment, nil
}

type staticWorkflowPlanner struct {
	spec routing.WorkflowSpec
	err  error
}

func (p staticWorkflowPlanner) Plan(context.Context, string) (routing.WorkflowSpec, error) {
	return p.spec, p.err
}

type countingWorkflowPlanner struct{ calls int }

func (p *countingWorkflowPlanner) Plan(context.Context, string) (routing.WorkflowSpec, error) {
	p.calls++
	return routing.WorkflowSpec{}, fmt.Errorf("planner should not be called")
}

type dynamicRunnerCompiler struct {
	definition workflow.Definition
	runner     model.Runner
}

func (c *dynamicRunnerCompiler) CompileDynamic(_ context.Context, definition workflow.Definition) (model.Runner, error) {
	c.definition = definition
	return c.runner, nil
}

type dynamicOutputRunner struct{ output string }

func (r dynamicOutputRunner) CreateSession(string) (string, error) { return "session", nil }
func (r dynamicOutputRunner) Run(_ string, _ string, _ model.ChatContent) ([]string, error) {
	return []string{r.output}, nil
}
func (r dynamicOutputRunner) Stream(_ context.Context, _ string, _ string, _ model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string, 1)
	errs := make(chan error)
	outputs <- r.output
	close(outputs)
	close(errs)
	return outputs, errs
}

func (e routeExecutor) Binding() routing.WorkflowRef { return e.ref }

func (e routeExecutor) Stream(_ context.Context, _ string, _ string, _ model.ChatContent) (<-chan string, <-chan error) {
	outputs := make(chan string, 1)
	errs := make(chan error)
	outputs <- e.output
	close(outputs)
	close(errs)
	return outputs, errs
}
func (r *fakeRecorder) Append(_ context.Context, _ ports.RunInvocation, kind, payload string) error {
	r.events = append(r.events, fmt.Sprintf("%s:%s", kind, payload))
	return nil
}
func (r *fakeRecorder) Finish(_ context.Context, _ ports.RunInvocation, err error) error {
	r.finished = true
	r.finishErr = err
	return nil
}
