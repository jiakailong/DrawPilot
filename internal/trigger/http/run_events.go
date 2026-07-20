package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"drawpilot/internal/domain/agent/ports"
	"github.com/gin-gonic/gin"
)

// RegisterRunEventRoutes exposes a finite SSE replay endpoint. Live chat
// delivery remains on /chat_stream; clients that lose that connection use the
// standard Last-Event-ID header to recover durable chunks from MySQL.
func RegisterRunEventRoutes(router gin.IRouter, reader ports.RunEventReader) {
	if router == nil || reader == nil {
		return
	}
	router.GET("/api/v1/runs/:runID/events", replayRunEvents(reader))
}

func replayRunEvents(reader ports.RunEventReader) gin.HandlerFunc {
	return func(c *gin.Context) {
		runID := strings.TrimSpace(c.Param("runID"))
		if runID == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "run id is required"})
			return
		}
		after, err := parseLastEventID(c.GetHeader("Last-Event-ID"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		events, err := reader.Replay(c.Request.Context(), runID, after, 200)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.Header("Content-Type", "text/event-stream;charset=utf-8")
		c.Header("Cache-Control", "no-cache, no-transform")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
		for _, event := range events {
			payload, err := json.Marshal(event)
			if err != nil {
				c.Error(fmt.Errorf("marshal replay event %d: %w", event.ID, err))
				return
			}
			_, _ = fmt.Fprintf(c.Writer, "id: %d\nevent: run_event\ndata: %s\n\n", event.ID, payload)
		}
		_, _ = fmt.Fprint(c.Writer, "event: done\ndata: replay_complete\n\n")
		c.Writer.Flush()
	}
}

func parseLastEventID(value string) (uint64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid Last-Event-ID %q", value)
	}
	return id, nil
}
