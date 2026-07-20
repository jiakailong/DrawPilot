package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"drawpilot/internal/domain/agent/ports"
	"github.com/gin-gonic/gin"
)

func TestRunEventReplayUsesLastEventID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	reader := &fakeRunEventReader{events: []ports.RunEvent{
		{ID: 8, RunID: "run-1", Type: "output", Payload: "first", CreatedAt: time.Now()},
		{ID: 9, RunID: "run-1", Type: "completed", Payload: "", CreatedAt: time.Now()},
	}}
	RegisterRunEventRoutes(router, reader)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/runs/run-1/events", nil)
	request.Header.Set("Last-Event-ID", "7")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	if reader.after != 7 || reader.runID != "run-1" {
		t.Fatalf("Replay arguments run=%q after=%d", reader.runID, reader.after)
	}
	body := response.Body.String()
	if !strings.Contains(body, "id: 8\nevent: run_event\n") || !strings.Contains(body, "id: 9\nevent: run_event\n") {
		t.Fatalf("SSE body = %q", body)
	}
}

type fakeRunEventReader struct {
	events []ports.RunEvent
	runID  string
	after  uint64
}

func (r *fakeRunEventReader) Replay(_ context.Context, runID string, after uint64, _ int) ([]ports.RunEvent, error) {
	r.runID, r.after = runID, after
	return r.events, nil
}
