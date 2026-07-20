package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"drawpilot/internal/app/config"
	appdrawing "drawpilot/internal/app/drawing"
	"drawpilot/internal/domain/agent/model"
	"drawpilot/internal/domain/tool"
	knowledgeinfra "drawpilot/internal/infrastructure/knowledge"
	"drawpilot/internal/infrastructure/persistence"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestBuildAuthComponentsWiresPersistentServiceAndEdDSAIssuer(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	service, issuer, sessions, err := buildAuthComponents(config.AuthSection{
		Enabled: true, Issuer: "drawpilot", Audience: "drawpilot-api",
		Ed25519PrivateKey: base64.StdEncoding.EncodeToString(privateKey), Ed25519PublicKey: base64.StdEncoding.EncodeToString(publicKey),
		AccessTTL: "15m", RefreshTTL: "336h",
	}, database)
	if err != nil {
		t.Fatalf("buildAuthComponents() error = %v", err)
	}
	if service == nil || issuer == nil || sessions == nil {
		t.Fatalf("components = service:%T issuer:%T sessions:%T", service, issuer, sessions)
	}
}

func TestRequeuePendingKnowledgeJobsPublishesEveryPendingJob(t *testing.T) {
	queue := &pendingKnowledgeQueue{}
	if err := requeuePendingKnowledgeJobs(context.Background(), pendingKnowledgeJobs{"job-1", "job-2"}, queue); err != nil {
		t.Fatalf("requeuePendingKnowledgeJobs() error = %v", err)
	}
	if got := strings.Join(queue.jobs, ","); got != "job-1,job-2" {
		t.Fatalf("enqueued=%q", got)
	}
}

type pendingKnowledgeJobs []string

func (j pendingKnowledgeJobs) ListPendingIngestionJobIDs(context.Context, int) ([]string, error) {
	return append([]string(nil), j...), nil
}

type pendingKnowledgeQueue struct{ jobs []string }

func (q *pendingKnowledgeQueue) Enqueue(_ context.Context, jobID string) error {
	q.jobs = append(q.jobs, jobID)
	return nil
}
func (*pendingKnowledgeQueue) Receive(context.Context) (knowledgeinfra.QueueMessage, error) {
	return knowledgeinfra.QueueMessage{}, knowledgeinfra.ErrQueueEmpty
}
func (*pendingKnowledgeQueue) Ack(context.Context, knowledgeinfra.QueueMessage) error { return nil }

func TestBuildPublishesConfiguredWorkflowDefinitions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agents.yaml")
	data := []byte(`
ai:
  agent:
    config:
      tables:
        draw:
          app-name: drawpilot
          agent: {agent-id: draw, agent-name: Draw, agent-desc: desc}
          module:
            ai-api: {base-url: https://example.invalid, api-key: key}
            chat-model:
              model: test
              tool-mcp-list:
                - local: {name: diagram.generate}
            agents:
              - {name: agent_analyst, instruction: analyze}
            runner: {agent-name: agent_analyst}
            workflow-definitions:
              - id: draw
                version: v1
                root: {type: agent, id: analyze, agent-ref: agent_analyst}
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	engine, err := Build(context.Background(), config.Application{
		App:    config.AppSection{Env: "test"},
		Server: config.ServerSection{Addr: ":0"},
		Agent:  config.AgentSection{ConfigPaths: []string{path}},
	}, zap.NewNop())
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if _, ok := engine.Workflows.Resolve("draw", "v1"); !ok {
		t.Fatal("configured workflow was not published")
	}
	if _, err := engine.ToolGateway.Call(context.Background(), tool.Call{
		ToolID: "diagram.generate",
		Arguments: map[string]any{"spec": map[string]any{
			"nodes": []any{map[string]any{"id": "api", "label": "API", "width": 120, "height": 60}},
		}},
	}); err != nil {
		t.Fatalf("configured local tool is unavailable: %v", err)
	}
}

func TestExposeDiscoveredGatewayToolsAddsOnlyMissingModelDeclarations(t *testing.T) {
	tables := map[string]model.AiAgentConfigTable{
		"draw": {
			Module: model.AgentModule{ChatModel: model.ChatModelConfig{ToolMCPList: []model.ToolMCPConfig{
				{Local: &model.LocalToolParameters{Name: "diagram.generate"}},
			}}},
		},
	}

	exposeDiscoveredGatewayTools(tables, []string{"baidu-search.web_search", "diagram.generate", "baidu-search.web_search"})
	got := tables["draw"].Module.ChatModel.ToolMCPList
	if len(got) != 2 {
		t.Fatalf("tool declarations = %#v, want local diagram and discovered Baidu tool", got)
	}
	if got[0].Local == nil || got[0].Local.Name != "diagram.generate" || got[1].Local == nil || got[1].Local.Name != "baidu-search.web_search" {
		t.Fatalf("tool declarations = %#v", got)
	}
}

func TestCanvasStateStoreForUsesMySQLBackedStoreWhenDatabaseIsAvailable(t *testing.T) {
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	store, err := canvasStateStoreFor(database)
	if err != nil {
		t.Fatalf("canvasStateStoreFor() error = %v", err)
	}
	if _, ok := store.(*persistence.CanvasStateStore); !ok {
		t.Fatalf("store type = %T, want durable CanvasStateStore", store)
	}
	if _, ok := store.(appdrawing.StateStore); !ok {
		t.Fatalf("store type = %T does not implement drawing StateStore", store)
	}
}

func TestBuildDefaultsToADKv2AndRunsVersionedWorkflowWithStateHandoff(t *testing.T) {
	var (
		mu       sync.Mutex
		requests [][]openAIWireMessage
	)
	responses := []string{
		"流程图：用户提交订单，订单服务校验后写入数据库。",
		"<mxfile><diagram id=\"draft\"><mxGraphModel/></diagram></mxfile>",
		"<mxfile><diagram id=\"final\"><mxGraphModel/></diagram></mxfile>",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var payload struct {
			Messages []openAIWireMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode upstream request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, payload.Messages)
		index := len(requests) - 1
		mu.Unlock()
		if index >= len(responses) {
			t.Errorf("unexpected extra model request %d", index+1)
			http.Error(w, "too many calls", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": responses[index]}}},
		})
	}))
	defer server.Close()

	path := filepath.Join(t.TempDir(), "agents.yaml")
	data := fmt.Sprintf(`
ai:
  agent:
    config:
      tables:
        draw:
          app-name: drawpilot
          agent: {agent-id: draw, agent-name: DrawPilot, agent-desc: test}
          module:
            ai-api: {base-url: %q, api-key: key, completions-path: v1/chat/completions}
            chat-model: {model: test-model}
            agents:
              - {name: analyst, instruction: "分析用户需求", output-key: analysis_result}
              - {name: drawer, instruction: "根据分析结果绘图：{analysis_result}", output-key: draft_diagram}
              - {name: reviewer, instruction: "检查绘图 XML：{draft_diagram}", output-key: final_result}
            workflow-definitions:
              - id: draw-chat
                version: v1
                root:
                  type: sequential
                  id: root
                  children:
                    - {type: agent, id: analyse, agent-ref: analyst}
                    - {type: agent, id: draft, agent-ref: drawer}
                    - {type: agent, id: review, agent-ref: reviewer}
            runner: {workflow-definition-id: draw-chat, workflow-version: v1}
`, server.URL)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	engine, err := Build(context.Background(), config.Application{
		App:    config.AppSection{Env: "test"},
		Server: config.ServerSection{Addr: ":0"},
		// Leave Runtime empty on purpose: ADK v2 is now the production default.
		Agent: config.AgentSection{ConfigPaths: []string{path}},
	}, zap.NewNop())
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	outputs, err := engine.ChatService.HandleMessage("draw", "user", "", "绘制订单流程")
	if err != nil {
		t.Fatalf("HandleMessage() error = %v", err)
	}
	if len(outputs) != 1 || outputs[0] != responses[2] {
		t.Fatalf("outputs = %#v, want final reviewer XML", outputs)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("model requests = %d, want 3", len(requests))
	}
	if got := wireSystemPrompt(requests[1]); !strings.Contains(got, responses[0]) {
		t.Fatalf("drawer prompt = %q, want analysis state %q", got, responses[0])
	}
	if got := wireSystemPrompt(requests[2]); !strings.Contains(got, responses[1]) {
		t.Fatalf("reviewer prompt = %q, want draft state %q", got, responses[1])
	}
}

type openAIWireMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func wireSystemPrompt(messages []openAIWireMessage) string {
	parts := make([]string, 0, len(messages))
	for _, message := range messages {
		if message.Role == "system" {
			parts = append(parts, message.Content)
		}
	}
	return strings.Join(parts, "\n")
}
