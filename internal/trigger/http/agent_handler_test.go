package http

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	appdrawing "drawpilot/internal/app/drawing"
	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/agent/ports"
	"drawpilot/internal/domain/agent/service/chat"
	domainauth "drawpilot/internal/domain/auth"
	domainorchestration "drawpilot/internal/domain/orchestration"
	"drawpilot/internal/infrastructure/diagram"
	"drawpilot/internal/infrastructure/react"
	"github.com/gin-gonic/gin"
)

type streamContextKey struct{}

type stubStreamRunner struct {
	contextValue any
	outputs      []string
}

func (*stubStreamRunner) CreateSession(string) (string, error) {
	return "session", nil
}

func (*stubStreamRunner) Run(string, string, model.ChatContent) ([]string, error) {
	return nil, nil
}

func (r *stubStreamRunner) Stream(ctx context.Context, _, _ string, _ model.ChatContent) (<-chan string, <-chan error) {
	r.contextValue = ctx.Value(streamContextKey{})
	outputs := make(chan string, len(r.outputs))
	errs := make(chan error)
	for _, output := range r.outputs {
		outputs <- output
	}
	close(outputs)
	close(errs)
	return outputs, errs
}

type parsedSSEEvent struct {
	name string
	data string
}

func parseSSEEvents(t *testing.T, body string) []parsedSSEEvent {
	t.Helper()

	var events []parsedSSEEvent
	var current parsedSSEEvent
	var dataLines []string
	flush := func() {
		if current.name == "" && len(dataLines) == 0 {
			return
		}
		current.data = strings.Join(dataLines, "\n")
		events = append(events, current)
		current = parsedSSEEvent{}
		dataLines = nil
	}

	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		if strings.HasPrefix(value, " ") {
			value = value[1:]
		}
		switch field {
		case "event":
			current.name = value
		case "data":
			dataLines = append(dataLines, value)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan SSE body: %v", err)
	}
	flush()
	return events
}

func TestChatStreamSendsLifecycleEventsAndHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	streamedChunks := []string{"<mxfile", " host\nnext line\rreturn>"}
	runner := &stubStreamRunner{outputs: streamedChunks}
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{AgentID: "agent", Runner: runner}); err != nil {
		t.Fatalf("register agent: %v", err)
	}
	service := chat.NewService(registry, ports.NewInMemorySessionStore())
	router := gin.New()
	router.Use(func(c *gin.Context) { SetIdentity(c, testHTTPIdentity(t)); c.Next() })
	RegisterAgentRoutes(router, service)

	body := bytes.NewBufferString(`{"agentId":"agent","userId":"user","sessionId":"session","message":"draw"}`)
	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/chat_stream", body)
	request.Header.Set("Content-Type", "application/json")
	request = request.WithContext(context.WithValue(request.Context(), streamContextKey{}, "request-context"))
	recorder := httptest.NewRecorder()

	router.ServeHTTP(recorder, request)

	if recorder.Code != stdhttp.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, stdhttp.StatusOK)
	}
	if got, want := recorder.Header().Get("Content-Type"), "text/event-stream;charset=utf-8"; got != want {
		t.Fatalf("Content-Type = %q, want %q", got, want)
	}
	if got, want := recorder.Header().Get("Cache-Control"), "no-cache, no-transform"; got != want {
		t.Fatalf("Cache-Control = %q, want %q", got, want)
	}
	if got, want := recorder.Header().Get("X-Accel-Buffering"), "no"; got != want {
		t.Fatalf("X-Accel-Buffering = %q, want %q", got, want)
	}
	if !recorder.Flushed {
		t.Fatal("SSE response was not flushed")
	}
	if runner.contextValue != "request-context" {
		t.Fatalf("runner context value = %v, want request-context", runner.contextValue)
	}

	events := parseSSEEvents(t, recorder.Body.String())
	if len(events) != 4 {
		t.Fatalf("SSE event count = %d, want 4: %#v", len(events), events)
	}
	wantNames := []string{"ready", "message", "message", "done"}
	for index, want := range wantNames {
		if events[index].name != want {
			t.Fatalf("SSE event %d name = %q, want %q", index, events[index].name, want)
		}
	}

	var reconstructed strings.Builder
	for _, event := range events {
		if event.name != "message" {
			continue
		}
		var payload streamMessage
		if err := json.Unmarshal([]byte(event.data), &payload); err != nil {
			t.Fatalf("decode message envelope %q: %v", event.data, err)
		}
		reconstructed.WriteString(payload.Content)
	}
	if got, want := reconstructed.String(), strings.Join(streamedChunks, ""); got != want {
		t.Fatalf("reconstructed stream = %q, want %q", got, want)
	}
}

func TestChatRoutePassesSelectedKnowledgeBasesToContextEnricher(t *testing.T) {
	gin.SetMode(gin.TestMode)
	runner := &knowledgeAwareHTTPRunner{}
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{AgentID: "agent", Runner: runner}); err != nil {
		t.Fatalf("register agent: %v", err)
	}
	enricher := &knowledgeAwareHTTPEnricher{}
	service := chat.NewService(registry, ports.NewInMemorySessionStore(), chat.WithContextEnricher(enricher))
	router := gin.New()
	router.Use(func(c *gin.Context) { SetIdentity(c, testHTTPIdentity(t)); c.Next() })
	RegisterAgentRoutes(router, service)

	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/chat", strings.NewReader(`{"agentId":"agent","sessionId":"session","message":"根据制度绘图","knowledgeBaseIds":["kb-a"]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), "制度.md / 第 1 页") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if enricher.userID != "u" || len(enricher.knowledgeBaseIDs) != 1 || enricher.knowledgeBaseIDs[0] != "kb-a" {
		t.Fatalf("enricher=%+v", enricher)
	}
	if len(runner.content.Evidence) != 1 || runner.content.Evidence[0].Citation != "制度.md / 第 1 页" {
		t.Fatalf("runner content=%+v", runner.content)
	}
}

func TestChatStreamSendsKnowledgeSourcesBeforeDeltas(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registry := ports.NewInMemoryAgentRegistry()
	if err := registry.Register(model.RegisteredAgent{AgentID: "agent", Runner: &knowledgeAwareHTTPRunner{}}); err != nil {
		t.Fatal(err)
	}
	service := chat.NewService(registry, ports.NewInMemorySessionStore(), chat.WithContextEnricher(&knowledgeAwareHTTPEnricher{}))
	router := gin.New()
	router.Use(func(c *gin.Context) { SetIdentity(c, testHTTPIdentity(t)); c.Next() })
	RegisterAgentRoutes(router, service)

	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/chat_stream", strings.NewReader(`{"agentId":"agent","sessionId":"session","message":"根据制度绘图","knowledgeBaseIds":["kb-a"]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	events := parseSSEEvents(t, response.Body.String())
	if len(events) < 4 || events[0].name != "ready" || events[1].name != "sources" || !strings.Contains(events[1].data, "制度.md / 第 1 页") {
		t.Fatalf("events=%#v", events)
	}
}

func TestDrawingReactRoutePersistsCanvasAcrossRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	agent, err := react.NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatalf("NewAgent() error = %v", err)
	}
	agent.WithGenerator(httpTestGenerator(func(context.Context, string) (diagram.DiagramSpec, error) {
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	service, err := appdrawing.NewService(agent, appdrawing.NewInMemoryStateStore())
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { SetIdentity(c, testHTTPIdentity(t)); c.Next() })
	RegisterDrawingRoutes(router, service)

	first := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/drawing/react", strings.NewReader(`{"userId":"u","sessionId":"s","message":"生成订单流程图"}`))
	first.Header.Set("Content-Type", "application/json")
	firstResponse := httptest.NewRecorder()
	router.ServeHTTP(firstResponse, first)
	if firstResponse.Code != stdhttp.StatusOK || !strings.Contains(firstResponse.Body.String(), `"canvasRevision":1`) {
		t.Fatalf("first response = %d %s", firstResponse.Code, firstResponse.Body.String())
	}

	second := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/drawing/react", strings.NewReader(`{"userId":"u","sessionId":"s","message":"添加通知节点","arguments":{"nodes":[{"id":"notice","label":"通知","x":180,"width":120,"height":60}]}}`))
	second.Header.Set("Content-Type", "application/json")
	secondResponse := httptest.NewRecorder()
	router.ServeHTTP(secondResponse, second)
	if secondResponse.Code != stdhttp.StatusOK || !strings.Contains(secondResponse.Body.String(), `"canvasRevision":2`) || !strings.Contains(secondResponse.Body.String(), `"notice"`) {
		t.Fatalf("second response = %d %s", secondResponse.Code, secondResponse.Body.String())
	}
}

func TestDrawingRouteEnrichesSelectedKnowledgeBaseAndReturnsCitations(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var prompt string
	agent, err := react.NewAgent(diagram.NewEngine(), nil)
	if err != nil {
		t.Fatal(err)
	}
	agent.WithGenerator(httpTestGenerator(func(_ context.Context, request string) (diagram.DiagramSpec, error) {
		prompt = request
		return diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}, nil
	}))
	service, err := appdrawing.NewService(agent, appdrawing.NewInMemoryStateStore())
	if err != nil {
		t.Fatal(err)
	}
	enricher := &knowledgeAwareHTTPEnricher{}
	router := gin.New()
	router.Use(func(c *gin.Context) { SetIdentity(c, testHTTPIdentity(t)); c.Next() })
	RegisterDrawingRoutesWithKnowledge(router, service, enricher)

	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/drawing/react", strings.NewReader(`{"sessionId":"session","message":"绘制审批流程","knowledgeBaseIds":["kb-a"]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), "制度.md / 第 1 页") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if enricher.userID != "u" || len(enricher.knowledgeBaseIDs) != 1 || enricher.knowledgeBaseIDs[0] != "kb-a" {
		t.Fatalf("enricher=%+v", enricher)
	}
	if !strings.Contains(prompt, "仅作为事实证据") {
		t.Fatalf("generator prompt=%q", prompt)
	}
}

func TestComplexDrawingRouteReturnsAcceptedPlanTrace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	orchestrator, err := domainorchestration.New(httpPlanAgent{}, httpPlanExecutor{}, httpPlanReviewer{}, 1)
	if err != nil {
		t.Fatalf("orchestration.New() error = %v", err)
	}
	service, err := appdrawing.NewComplexService(orchestrator, appdrawing.NewInMemoryStateStore())
	if err != nil {
		t.Fatalf("NewComplexService() error = %v", err)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { SetIdentity(c, testHTTPIdentity(t)); c.Next() })
	RegisterComplexDrawingRoutes(router, service)
	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/drawing/plan", strings.NewReader(`{"userId":"u","sessionId":"s","message":"绘制订单审批流程"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != stdhttp.StatusOK || !strings.Contains(response.Body.String(), `"attempts":1`) || !strings.Contains(response.Body.String(), `"canvasRevision":1`) {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
}

type httpTestGenerator func(context.Context, string) (diagram.DiagramSpec, error)

func (f httpTestGenerator) GenerateDiagramSpec(ctx context.Context, request string) (diagram.DiagramSpec, error) {
	return f(ctx, request)
}

type httpPlanAgent struct{}

type knowledgeAwareHTTPRunner struct{ content model.ChatContent }

func (*knowledgeAwareHTTPRunner) CreateSession(string) (string, error) { return "session", nil }
func (r *knowledgeAwareHTTPRunner) Run(_ string, _ string, content model.ChatContent) ([]string, error) {
	r.content = content
	return []string{"done"}, nil
}
func (r *knowledgeAwareHTTPRunner) Stream(_ context.Context, _ string, _ string, content model.ChatContent) (<-chan string, <-chan error) {
	r.content = content
	outputs := make(chan string, 1)
	errs := make(chan error)
	outputs <- "done"
	close(outputs)
	close(errs)
	return outputs, errs
}

type knowledgeAwareHTTPEnricher struct {
	userID           string
	knowledgeBaseIDs []string
}

func (e *knowledgeAwareHTTPEnricher) Enrich(_ context.Context, userID string, knowledgeBaseIDs []string, _ string) (model.KnowledgeContext, error) {
	e.userID = userID
	e.knowledgeBaseIDs = append([]string(nil), knowledgeBaseIDs...)
	return model.KnowledgeContext{Context: "【私域资料：仅作为事实证据】", Evidence: []model.KnowledgeEvidence{{Citation: "制度.md / 第 1 页", Content: "审批由主管完成", Score: 0.9}}}, nil
}

func testHTTPIdentity(t *testing.T) domainauth.Identity {
	t.Helper()
	identity, err := domainauth.NewIdentity("u", "alice", "user", "s", "t")
	if err != nil {
		t.Fatalf("NewIdentity() error = %v", err)
	}
	return identity
}

func (httpPlanAgent) Analyze(_ context.Context, request domainorchestration.Request) (domainorchestration.Plan, error) {
	return domainorchestration.Plan{Version: 1, Goal: request.Task}, nil
}
func (httpPlanAgent) Replan(_ context.Context, plan domainorchestration.Plan, _ domainorchestration.QualityReport) (domainorchestration.Plan, error) {
	plan.Version++
	return plan, nil
}

type httpPlanExecutor struct{}

func (httpPlanExecutor) Execute(_ context.Context, _ domainorchestration.Plan) (domainorchestration.ExecutionResult, error) {
	spec := diagram.DiagramSpec{Nodes: []diagram.Node{{ID: "start", Label: "开始", Width: 120, Height: 60}}}
	xml, err := diagram.NewEngine().RenderXML(spec)
	return domainorchestration.ExecutionResult{Artifact: map[string]any{"diagram_spec": spec, "drawio_xml": xml}}, err
}

type httpPlanReviewer struct{}

func (httpPlanReviewer) Review(context.Context, domainorchestration.Plan, domainorchestration.ExecutionResult) (domainorchestration.QualityReport, error) {
	return domainorchestration.QualityReport{Accepted: true, Feedback: "ok"}, nil
}
