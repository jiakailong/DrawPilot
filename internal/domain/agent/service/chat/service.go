package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"

	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/routing"
	"drawpilot/pkg/types"
)

type Service struct {
	registry   ports.AgentRegistry
	sessions   ports.SessionStore
	recorder   ports.RunRecorder
	enricher   ContextEnricher
	classifier routing.Classifier
	selector   routing.Selector
	catalog    ports.ExecutorCatalog
	planner    routing.WorkflowPlanner
	planCount  atomic.Uint64
}

type Result struct {
	Outputs    []string
	Evidence   []model.KnowledgeEvidence
	NoEvidence bool
}

type Option func(*Service)

// ContextEnricher resolves private knowledge only from the authenticated
// command identity and explicitly selected knowledge bases. It is kept as an
// application-facing port so chat does not depend on a particular vector DB
// or retrieval implementation.
type ContextEnricher interface {
	Enrich(context.Context, string, []string, string) (model.KnowledgeContext, error)
}

func WithRunRecorder(recorder ports.RunRecorder) Option {
	return func(service *Service) {
		service.recorder = recorder
	}
}

func WithContextEnricher(enricher ContextEnricher) Option {
	return func(service *Service) {
		service.enricher = enricher
	}
}

// WithWorkflowRouting enables per-Run workflow selection. Supplying nil for
// any dependency leaves the service on its existing fixed-runner path.
func WithWorkflowRouting(classifier routing.Classifier, selector routing.Selector, catalog ports.ExecutorCatalog) Option {
	return func(service *Service) {
		service.classifier = classifier
		service.selector = selector
		service.catalog = catalog
	}
}

// WithDynamicWorkflowPlanning enables the opt-in LLM planner only for
// RegisteredAgents whose own YAML policy has enabled it. A nil planner keeps
// every agent on the static, configuration-driven routing path.
func WithDynamicWorkflowPlanning(planner routing.WorkflowPlanner) Option {
	return func(service *Service) {
		service.planner = planner
	}
}

func NewService(registry ports.AgentRegistry, sessions ports.SessionStore, options ...Option) *Service {
	service := &Service{registry: registry, sessions: sessions}
	for _, option := range options {
		if option != nil {
			option(service)
		}
	}
	return service
}

func (s *Service) QueryAgentConfigList() []model.AgentSummary {
	registered := s.registry.List()
	sort.Slice(registered, func(i, j int) bool {
		return registered[i].AgentID < registered[j].AgentID
	})
	agents := make([]model.AgentSummary, 0, len(registered))
	for _, agent := range registered {
		agents = append(agents, model.AgentSummary{
			AgentID:   agent.AgentID,
			AgentName: agent.AgentName,
			AgentDesc: agent.AgentDesc,
		})
	}
	return agents
}

func (s *Service) CreateSession(agentID, userID string) (string, error) {
	if sessionID, ok := s.sessions.Get(userID, agentID); ok {
		return sessionID, nil
	}
	registered, ok := s.registry.Get(agentID)
	if !ok || registered.Runner == nil {
		return "", types.NewAppError(types.CodeAgentNotFound, types.InfoAgentNotFound)
	}
	sessionID, err := registered.Runner.CreateSession(userID)
	if err != nil {
		return "", err
	}
	if err := s.sessions.Set(userID, agentID, sessionID); err != nil {
		return "", err
	}
	return sessionID, nil
}

func (s *Service) HandleMessage(agentID, userID, sessionID, message string) ([]string, error) {
	content := model.ChatContent{Texts: []model.TextPart{{Message: message}}}
	return s.HandleCommand(model.ChatCommand{
		AgentID:   agentID,
		UserID:    userID,
		SessionID: sessionID,
		Message:   message,
		Content:   content,
	})
}

func (s *Service) HandleCommand(command model.ChatCommand) ([]string, error) {
	result, err := s.HandleCommandResult(command)
	if err != nil {
		return nil, err
	}
	return result.Outputs, nil
}

func (s *Service) HandleCommandResult(command model.ChatCommand) (result Result, runErr error) {
	command, err := s.PrepareCommand(context.Background(), command)
	if err != nil {
		return Result{}, err
	}
	resolved, err := s.resolveExecution(context.Background(), command)
	if err != nil {
		return Result{}, err
	}
	invocation, err := s.startRecording(context.Background(), resolved.registered, command.UserID, resolved.sessionID, resolved.binding)
	if err != nil {
		return Result{}, err
	}
	if invocation.RunID != "" {
		defer func() {
			if err := s.recorder.Finish(context.Background(), invocation, runErr); err != nil && runErr == nil {
				runErr = err
			}
		}()
	}
	if invocation.RunID != "" {
		if err := s.appendAuditEvents(context.Background(), invocation, resolved.auditEvents); err != nil {
			return Result{}, err
		}
	}
	if invocation.RunID != "" && resolved.binding != nil {
		if err := s.appendRouteSelected(context.Background(), invocation, *resolved.binding); err != nil {
			return Result{}, err
		}
	}
	if invocation.RunID != "" && len(command.KnowledgeBaseIDs) > 0 {
		if err := s.appendRAGRetrieved(context.Background(), invocation, command); err != nil {
			return Result{}, err
		}
	}
	if invocation.RunID != "" {
		if err := s.recorder.Append(context.Background(), invocation, "input", commandText(command)); err != nil {
			return Result{}, err
		}
	}
	var outputs []string
	if resolved.executor == nil {
		outputs, runErr = resolved.registered.Runner.Run(command.UserID, resolved.sessionID, command.Content)
	} else {
		outputs, runErr = collectExecutorOutput(context.Background(), resolved.executor, command.UserID, resolved.sessionID, command.Content)
	}
	if runErr != nil {
		return Result{}, runErr
	}
	if invocation.RunID != "" {
		for _, output := range outputs {
			if err := s.recorder.Append(context.Background(), invocation, "output", output); err != nil {
				return Result{}, err
			}
		}
	}
	return Result{Outputs: outputs, Evidence: append([]model.KnowledgeEvidence(nil), command.Content.Evidence...), NoEvidence: command.Content.NoEvidence}, nil
}

func (s *Service) HandleMessageStream(ctx context.Context, agentID, userID, sessionID, message string) (<-chan string, <-chan error) {
	return s.HandleCommandStream(ctx, model.ChatCommand{
		AgentID:   agentID,
		UserID:    userID,
		SessionID: sessionID,
		Message:   message,
		Content:   model.ChatContent{Texts: []model.TextPart{{Message: message}}},
	})
}

func (s *Service) HandleCommandStream(ctx context.Context, command model.ChatCommand) (<-chan string, <-chan error) {
	command, err := s.PrepareCommand(ctx, command)
	if err != nil {
		outputs := make(chan string)
		errs := make(chan error, 1)
		errs <- err
		close(outputs)
		close(errs)
		return outputs, errs
	}
	return s.HandlePreparedCommandStream(ctx, command)
}

// PrepareCommand enriches one already-authenticated user request before it is
// streamed. HTTP callers use it to emit a dedicated source event before the
// first model delta without running a second retrieval.
func (s *Service) PrepareCommand(ctx context.Context, command model.ChatCommand) (model.ChatCommand, error) {
	return s.enrichCommand(ctx, command)
}

func (s *Service) HandlePreparedCommandStream(ctx context.Context, command model.ChatCommand) (<-chan string, <-chan error) {
	resolved, err := s.resolveExecution(ctx, command)
	if err != nil {
		outputs := make(chan string)
		errs := make(chan error, 1)
		errs <- err
		close(outputs)
		close(errs)
		return outputs, errs
	}
	outputs := make(chan string, 8)
	errs := make(chan error, 1)
	go s.recordAndForwardStream(ctx, resolved, command, outputs, errs)
	return outputs, errs
}

func (s *Service) enrichCommand(ctx context.Context, command model.ChatCommand) (model.ChatCommand, error) {
	if s == nil || s.enricher == nil || len(command.KnowledgeBaseIDs) == 0 {
		return command, nil
	}
	contextPayload, err := s.enricher.Enrich(ctx, command.UserID, append([]string(nil), command.KnowledgeBaseIDs...), commandText(command))
	if err != nil {
		return model.ChatCommand{}, fmt.Errorf("retrieve knowledge context: %w", err)
	}
	if strings.TrimSpace(contextPayload.Context) != "" {
		command.Content.Texts = append(command.Content.Texts, model.TextPart{Message: contextPayload.Context})
	}
	command.Content.Evidence = append([]model.KnowledgeEvidence(nil), contextPayload.Evidence...)
	command.Content.NoEvidence = contextPayload.NoEvidence
	command.Content.Metrics = contextPayload.Metrics
	return command, nil
}

func (s *Service) recordAndForwardStream(ctx context.Context, resolved resolvedExecution, command model.ChatCommand, outputs chan<- string, errs chan<- error) {
	defer close(outputs)
	defer close(errs)
	invocation, err := s.startRecording(ctx, resolved.registered, command.UserID, resolved.sessionID, resolved.binding)
	if err != nil {
		errs <- err
		return
	}
	if invocation.RunID != "" {
		if err := s.appendAuditEvents(ctx, invocation, resolved.auditEvents); err != nil {
			_ = s.recorder.Finish(ctx, invocation, err)
			errs <- err
			return
		}
		if resolved.binding != nil {
			if err := s.appendRouteSelected(ctx, invocation, *resolved.binding); err != nil {
				_ = s.recorder.Finish(ctx, invocation, err)
				errs <- err
				return
			}
		}
		if len(command.KnowledgeBaseIDs) > 0 {
			if err := s.appendRAGRetrieved(ctx, invocation, command); err != nil {
				_ = s.recorder.Finish(ctx, invocation, err)
				errs <- err
				return
			}
		}
		if err := s.recorder.Append(ctx, invocation, "input", commandText(command)); err != nil {
			_ = s.recorder.Finish(ctx, invocation, err)
			errs <- err
			return
		}
	}

	var rawOutputs <-chan string
	var rawErrors <-chan error
	if resolved.executor != nil {
		rawOutputs, rawErrors = resolved.executor.Stream(ctx, command.UserID, resolved.sessionID, command.Content)
	} else {
		rawOutputs, rawErrors = resolved.registered.Runner.Stream(ctx, command.UserID, resolved.sessionID, command.Content)
	}
	var streamErr error
	for rawOutputs != nil || rawErrors != nil {
		select {
		case <-ctx.Done():
			streamErr = ctx.Err()
			rawOutputs = nil
			rawErrors = nil
		case output, ok := <-rawOutputs:
			if !ok {
				rawOutputs = nil
				continue
			}
			if invocation.RunID != "" && streamErr == nil {
				if err := s.recorder.Append(ctx, invocation, "output", output); err != nil {
					streamErr = err
				}
			}
			if streamErr == nil {
				select {
				case outputs <- output:
				case <-ctx.Done():
					streamErr = ctx.Err()
				}
			}
		case err, ok := <-rawErrors:
			if !ok {
				rawErrors = nil
				continue
			}
			if err != nil && streamErr == nil {
				streamErr = err
			}
		}
	}
	if invocation.RunID != "" {
		finishContext := ctx
		if ctx.Err() != nil {
			// Record cancellation with a live context so a client disconnect
			// cannot leave the durable run in "running" forever.
			finishContext = context.Background()
		}
		if err := s.recorder.Finish(finishContext, invocation, streamErr); err != nil && streamErr == nil {
			streamErr = err
		}
	}
	if streamErr != nil && ctx.Err() == nil {
		errs <- streamErr
	}
}

func (s *Service) startRecording(ctx context.Context, registered model.RegisteredAgent, userID, sessionID string, binding *routing.Binding) (ports.RunInvocation, error) {
	if s.recorder == nil {
		return ports.RunInvocation{}, nil
	}
	invocation := ports.RunInvocation{
		AppName:   registered.AppName,
		AgentID:   registered.AgentID,
		UserID:    userID,
		SessionID: sessionID,
	}
	if binding != nil {
		invocation.WorkflowID = binding.Workflow.ID
		invocation.WorkflowVersion = binding.Workflow.Version
		invocation.WorkflowDigest = binding.Workflow.Digest
		invocation.Intent = string(binding.Intent)
		invocation.SelectionSource = binding.SelectionSource
	}
	return s.recorder.Start(ctx, invocation)
}

func commandText(command model.ChatCommand) string {
	if command.Message != "" {
		return command.Message
	}
	if len(command.Content.Texts) == 0 {
		return ""
	}
	return command.Content.Texts[0].Message
}

type resolvedExecution struct {
	registered  model.RegisteredAgent
	sessionID   string
	executor    ports.ChatExecutor
	binding     *routing.Binding
	auditEvents []auditEvent
}

type auditEvent struct {
	kind    string
	payload string
}

func (s *Service) resolveExecution(ctx context.Context, command model.ChatCommand) (resolvedExecution, error) {
	registered, ok := s.registry.Get(command.AgentID)
	if !ok || registered.Runner == nil {
		return resolvedExecution{}, types.NewAppError(types.CodeAgentNotFound, types.InfoAgentNotFound)
	}
	sessionID := command.SessionID
	if sessionID == "" {
		var err error
		sessionID, err = s.CreateSession(command.AgentID, command.UserID)
		if err != nil {
			return resolvedExecution{}, err
		}
	}
	if len(command.Content.Texts) == 0 && command.Message != "" {
		command.Content.Texts = []model.TextPart{{Message: command.Message}}
	}
	if len(command.Content.Texts) == 0 && len(command.Content.Files) == 0 && len(command.Content.InlineDatas) == 0 {
		return resolvedExecution{}, fmt.Errorf("chat content is required")
	}
	resolved := resolvedExecution{registered: registered, sessionID: sessionID}
	binding, executor, routed, auditEvents, err := s.selectExecutor(ctx, registered, command)
	if err != nil {
		return resolvedExecution{}, err
	}
	if routed {
		resolved.binding = &binding
		resolved.executor = executor
		resolved.auditEvents = auditEvents
	}
	return resolved, nil
}

func (s *Service) selectExecutor(ctx context.Context, registered model.RegisteredAgent, command model.ChatCommand) (routing.Binding, ports.ChatExecutor, bool, []auditEvent, error) {
	if s.classifier == nil || s.selector == nil || len(registered.WorkflowRoutes) == 0 || strings.TrimSpace(registered.DefaultWorkflow.ID) == "" {
		return routing.Binding{}, nil, false, nil, nil
	}
	assessment, err := s.classifier.Classify(ctx, commandText(command))
	if err != nil {
		assessment = routing.Assessment{Intent: routing.IntentUnknown, Confidence: 0, Source: "fallback"}
	}
	if s.shouldPlanDynamicWorkflow(registered, assessment) {
		binding, executor, plannedEvent, planErr := s.planDynamicWorkflow(ctx, registered, commandText(command), assessment)
		if planErr == nil {
			return binding, executor, true, []auditEvent{plannedEvent}, nil
		}
		binding, executor, err := s.selectConfiguredExecutor(registered, assessment)
		if err != nil {
			return routing.Binding{}, nil, false, nil, err
		}
		events := []auditEvent{{kind: "workflow_plan_rejected", payload: auditErrorPayload(planErr)}}
		return binding, executor, true, events, nil
	}
	binding, executor, err := s.selectConfiguredExecutor(registered, assessment)
	if err != nil {
		return routing.Binding{}, nil, false, nil, err
	}
	return binding, executor, true, nil, nil
}

func (s *Service) selectConfiguredExecutor(registered model.RegisteredAgent, assessment routing.Assessment) (routing.Binding, ports.ChatExecutor, error) {
	candidates := make([]routing.Candidate, 0, len(registered.WorkflowRoutes))
	for _, route := range registered.WorkflowRoutes {
		ref := workflowRefForRoute(registered, route)
		candidates = append(candidates, routing.Candidate{
			Intent: routing.Intent(route.Intent), Workflow: ref, Priority: route.Priority, Enabled: route.Enabled,
		})
	}
	binding, err := s.selector.Select(assessment, candidates, registered.DefaultWorkflow)
	if err != nil {
		return routing.Binding{}, nil, err
	}
	executor, ok := s.resolveCatalogExecutor(registered, binding.Workflow)
	if !ok {
		fallback := routing.Binding{Workflow: registered.DefaultWorkflow, Intent: assessment.Intent, SelectionSource: "fallback"}
		executor, ok = s.resolveCatalogExecutor(registered, fallback.Workflow)
		if !ok {
			return routing.Binding{}, nil, fmt.Errorf("workflow executor %q version %q is not registered", binding.Workflow.ID, binding.Workflow.Version)
		}
		binding = fallback
	}
	return binding, executor, nil
}

func (s *Service) resolveCatalogExecutor(registered model.RegisteredAgent, ref routing.WorkflowRef) (ports.ChatExecutor, bool) {
	if s.catalog != nil {
		if executor, ok := s.catalog.Resolve(ref); ok {
			return executor, true
		}
	}
	for _, runtime := range registered.WorkflowRuntimes {
		if sameWorkflowTarget(runtime.Binding, ref) && runtime.Runner != nil {
			return NewRunnerExecutor(runtime.Binding, runtime.Runner), true
		}
	}
	if sameWorkflowTarget(registered.DefaultWorkflow, ref) && registered.Runner != nil {
		return NewRunnerExecutor(registered.DefaultWorkflow, registered.Runner), true
	}
	return nil, false
}

func workflowRefForRoute(registered model.RegisteredAgent, route model.WorkflowRouteConfig) routing.WorkflowRef {
	ref := routing.WorkflowRef{ID: route.WorkflowID, Version: route.WorkflowVersion, Executor: route.Executor}
	for _, runtime := range registered.WorkflowRuntimes {
		if sameWorkflowTarget(runtime.Binding, ref) {
			return runtime.Binding
		}
	}
	if sameWorkflowTarget(registered.DefaultWorkflow, ref) {
		return registered.DefaultWorkflow
	}
	return ref
}

func sameWorkflowTarget(left, right routing.WorkflowRef) bool {
	return left.ID == right.ID && left.Version == right.Version && left.Executor == right.Executor
}

func (s *Service) appendRouteSelected(ctx context.Context, invocation ports.RunInvocation, binding routing.Binding) error {
	payload, err := routeBindingPayload(binding)
	if err != nil {
		return err
	}
	if err := s.recorder.Append(ctx, invocation, "route_selected", payload); err != nil {
		return err
	}
	if binding.SelectionSource == "fallback" {
		return s.recorder.Append(ctx, invocation, "route_fallback", payload)
	}
	return nil
}

func (s *Service) appendRAGRetrieved(ctx context.Context, invocation ports.RunInvocation, command model.ChatCommand) error {
	chunkIDs := make([]string, 0, len(command.Content.Evidence))
	for _, evidence := range command.Content.Evidence {
		if id := strings.TrimSpace(evidence.ChunkID); id != "" {
			chunkIDs = append(chunkIDs, id)
		}
	}
	payload, err := json.Marshal(struct {
		KnowledgeBaseCount int      `json:"knowledge_base_count"`
		DenseCandidates    int      `json:"dense_candidates"`
		LexicalCandidates  int      `json:"lexical_candidates"`
		RRFCandidates      int      `json:"rrf_candidates"`
		RerankedCandidates int      `json:"reranked_candidates"`
		CitationChunkIDs   []string `json:"citation_chunk_ids"`
		NoEvidence         bool     `json:"no_evidence"`
	}{
		KnowledgeBaseCount: len(command.KnowledgeBaseIDs), DenseCandidates: command.Content.Metrics.DenseCandidates,
		LexicalCandidates: command.Content.Metrics.LexicalCandidates, RRFCandidates: command.Content.Metrics.RRFCandidates,
		RerankedCandidates: command.Content.Metrics.RerankedCandidates, CitationChunkIDs: chunkIDs, NoEvidence: command.Content.NoEvidence,
	})
	if err != nil {
		return fmt.Errorf("marshal rag retrieval audit: %w", err)
	}
	return s.recorder.Append(ctx, invocation, "rag_retrieved", string(payload))
}

func routeBindingPayload(binding routing.Binding) (string, error) {
	payload, err := json.Marshal(struct {
		WorkflowID      string `json:"workflow_id"`
		WorkflowVersion string `json:"workflow_version"`
		WorkflowDigest  string `json:"workflow_digest"`
		Intent          string `json:"intent"`
		SelectionSource string `json:"selection_source"`
	}{
		WorkflowID: binding.Workflow.ID, WorkflowVersion: binding.Workflow.Version, WorkflowDigest: binding.Workflow.Digest,
		Intent: string(binding.Intent), SelectionSource: binding.SelectionSource,
	})
	if err != nil {
		return "", fmt.Errorf("marshal route selection: %w", err)
	}
	return string(payload), nil
}

func (s *Service) shouldPlanDynamicWorkflow(registered model.RegisteredAgent, assessment routing.Assessment) bool {
	return registered.DynamicWorkflow.Enabled && registered.DynamicWorkflowCompiler != nil && s.planner != nil &&
		assessment.Intent == routing.IntentComplexGenerate && assessment.Source == "llm" && assessment.Confidence >= 0.90
}

func (s *Service) planDynamicWorkflow(ctx context.Context, registered model.RegisteredAgent, message string, assessment routing.Assessment) (routing.Binding, ports.ChatExecutor, auditEvent, error) {
	spec, err := s.planner.Plan(ctx, message)
	if err != nil {
		return routing.Binding{}, nil, auditEvent{}, fmt.Errorf("plan dynamic workflow: %w", err)
	}
	policy := routing.DynamicPolicy{
		AllowedAgentRefs:  append([]string(nil), registered.DynamicWorkflow.AllowedAgentRefs...),
		MaxDepth:          registered.DynamicWorkflow.MaxDepth,
		MaxNodes:          registered.DynamicWorkflow.MaxNodes,
		MaxParallelism:    registered.DynamicWorkflow.MaxParallelism,
		MaxLoopIterations: registered.DynamicWorkflow.MaxLoopIterations,
	}
	sequence := s.planCount.Add(1)
	definition, err := spec.ToDefinition(fmt.Sprintf("dynamic/%s/%d", registered.AgentID, sequence), "v1", policy)
	if err != nil {
		return routing.Binding{}, nil, auditEvent{}, fmt.Errorf("validate dynamic workflow: %w", err)
	}
	runner, err := registered.DynamicWorkflowCompiler.CompileDynamic(ctx, definition)
	if err != nil {
		return routing.Binding{}, nil, auditEvent{}, fmt.Errorf("compile dynamic workflow: %w", err)
	}
	if runner == nil {
		return routing.Binding{}, nil, auditEvent{}, fmt.Errorf("compile dynamic workflow: runner is required")
	}
	ref := routing.WorkflowRef{ID: definition.ID, Version: definition.Version, Digest: definition.Digest, Executor: "adk_v2"}
	binding := routing.Binding{Workflow: ref, Intent: assessment.Intent, SelectionSource: "llm_plan"}
	payload, err := workflowPlannedPayload(binding, spec)
	if err != nil {
		return routing.Binding{}, nil, auditEvent{}, err
	}
	return binding, NewRunnerExecutor(ref, runner), auditEvent{kind: "workflow_planned", payload: payload}, nil
}

func workflowPlannedPayload(binding routing.Binding, spec routing.WorkflowSpec) (string, error) {
	payload, err := json.Marshal(struct {
		WorkflowID      string               `json:"workflow_id"`
		WorkflowVersion string               `json:"workflow_version"`
		WorkflowDigest  string               `json:"workflow_digest"`
		Intent          string               `json:"intent"`
		SelectionSource string               `json:"selection_source"`
		Spec            routing.WorkflowSpec `json:"spec"`
	}{
		WorkflowID: binding.Workflow.ID, WorkflowVersion: binding.Workflow.Version, WorkflowDigest: binding.Workflow.Digest,
		Intent: string(binding.Intent), SelectionSource: binding.SelectionSource, Spec: spec,
	})
	if err != nil {
		return "", fmt.Errorf("marshal dynamic workflow plan: %w", err)
	}
	return string(payload), nil
}

func auditErrorPayload(err error) string {
	payload, marshalErr := json.Marshal(struct {
		Reason string `json:"reason"`
	}{Reason: err.Error()})
	if marshalErr != nil {
		return `{"reason":"dynamic workflow plan rejected"}`
	}
	return string(payload)
}

func (s *Service) appendAuditEvents(ctx context.Context, invocation ports.RunInvocation, events []auditEvent) error {
	for _, event := range events {
		if event.kind == "" {
			continue
		}
		if err := s.recorder.Append(ctx, invocation, event.kind, event.payload); err != nil {
			return err
		}
	}
	return nil
}

func collectExecutorOutput(ctx context.Context, executor ports.ChatExecutor, userID, sessionID string, content model.ChatContent) ([]string, error) {
	if executor == nil {
		return nil, errRunnerExecutorRequired
	}
	outputs, errs := executor.Stream(ctx, userID, sessionID, content)
	result := make([]string, 0, 1)
	for outputs != nil || errs != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case output, ok := <-outputs:
			if !ok {
				outputs = nil
				continue
			}
			result = append(result, output)
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

var errRunnerExecutorRequired = errors.New("chat runner executor is required")
