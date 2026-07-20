// Package runtime provides durable agent-run telemetry. MySQL is the source
// of truth; Redis Streams is a short-lived fan-out/reconnect acceleration.
package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"drawpilot/internal/domain/agent/ports"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

const redisRunStreamPrefix = "drawpilot:run-events:"

type runModel struct {
	RunID           string `gorm:"primaryKey;size:64"`
	AppName         string `gorm:"size:128;index"`
	AgentID         string `gorm:"size:128;index"`
	UserID          string `gorm:"size:128;index"`
	SessionID       string `gorm:"size:128;index"`
	WorkflowID      string `gorm:"size:128;index"`
	WorkflowVersion string `gorm:"size:64"`
	WorkflowDigest  string `gorm:"size:128"`
	Intent          string `gorm:"size:64;index"`
	SelectionSource string `gorm:"size:64"`
	Status          string `gorm:"size:16;index"`
	ErrorText       string `gorm:"type:text"`
	StartedAt       time.Time
	FinishedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (runModel) TableName() string { return "agent_runs" }

type eventModel struct {
	ID        uint64    `gorm:"primaryKey;autoIncrement"`
	RunID     string    `gorm:"size:64;not null;index:idx_run_event_id,priority:1"`
	Type      string    `gorm:"size:64;not null"`
	Payload   string    `gorm:"type:longtext"`
	CreatedAt time.Time `gorm:"index:idx_run_event_id,priority:2"`
}

func (eventModel) TableName() string { return "agent_run_events" }

type Recorder struct {
	db     *gorm.DB
	redis  *redis.Client
	prefix string
}

// NewRecorder migrates the small operational schema. Call it only after
// MySQL has passed the startup health check.
func NewRecorder(db *gorm.DB, redisClient *redis.Client) (*Recorder, error) {
	if db == nil {
		return nil, fmt.Errorf("mysql database is required for run recorder")
	}
	if err := db.AutoMigrate(&runModel{}, &eventModel{}); err != nil {
		return nil, fmt.Errorf("migrate agent run tables: %w", err)
	}
	return &Recorder{db: db, redis: redisClient, prefix: redisRunStreamPrefix}, nil
}

func (r *Recorder) Start(ctx context.Context, invocation ports.RunInvocation) (ports.RunInvocation, error) {
	if r == nil || r.db == nil {
		return ports.RunInvocation{}, fmt.Errorf("run recorder is not configured")
	}
	if strings.TrimSpace(invocation.RunID) == "" {
		id, err := newRunID()
		if err != nil {
			return ports.RunInvocation{}, err
		}
		invocation.RunID = id
	}
	if strings.TrimSpace(invocation.AgentID) == "" || strings.TrimSpace(invocation.SessionID) == "" {
		return ports.RunInvocation{}, fmt.Errorf("agent id and session id are required for run recording")
	}
	now := time.Now().UTC()
	model := runModel{
		RunID: invocation.RunID, AppName: invocation.AppName, AgentID: invocation.AgentID,
		UserID: invocation.UserID, SessionID: invocation.SessionID, WorkflowID: invocation.WorkflowID,
		WorkflowVersion: invocation.WorkflowVersion, WorkflowDigest: invocation.WorkflowDigest,
		Intent: invocation.Intent, SelectionSource: invocation.SelectionSource, Status: "running", StartedAt: now,
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		return ports.RunInvocation{}, fmt.Errorf("create agent run: %w", err)
	}
	if err := r.Append(ctx, invocation, "started", ""); err != nil {
		return ports.RunInvocation{}, err
	}
	return invocation, nil
}

func (r *Recorder) Append(ctx context.Context, invocation ports.RunInvocation, kind, payload string) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("run recorder is not configured")
	}
	if strings.TrimSpace(invocation.RunID) == "" || strings.TrimSpace(kind) == "" {
		return fmt.Errorf("run id and event type are required")
	}
	event := eventModel{RunID: invocation.RunID, Type: kind, Payload: payload, CreatedAt: time.Now().UTC()}
	if err := r.db.WithContext(ctx).Create(&event).Error; err != nil {
		return fmt.Errorf("append agent run event: %w", err)
	}
	if r.redis != nil {
		// MySQL has committed before the hot cache is updated. A Redis outage
		// must not lose an auditable event or fail a completed user request;
		// Replay always falls back to MySQL.
		_ = r.redis.XAdd(ctx, &redis.XAddArgs{
			Stream: r.streamKey(invocation.RunID),
			MaxLen: 2048,
			Approx: true,
			Values: map[string]any{
				"event_id": fmt.Sprint(event.ID), "type": event.Type,
				"payload": event.Payload, "created_at": event.CreatedAt.Format(time.RFC3339Nano),
			},
		}).Err()
	}
	return nil
}

func (r *Recorder) Finish(ctx context.Context, invocation ports.RunInvocation, runErr error) error {
	if r == nil || r.db == nil {
		return fmt.Errorf("run recorder is not configured")
	}
	now := time.Now().UTC()
	status, errorText := "completed", ""
	if runErr != nil {
		status, errorText = "failed", runErr.Error()
	}
	result := r.db.WithContext(ctx).Model(&runModel{}).Where("run_id = ?", invocation.RunID).Updates(map[string]any{
		"status": status, "error_text": errorText, "finished_at": &now,
	})
	if result.Error != nil {
		return fmt.Errorf("finish agent run: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("finish agent run: run %q was not found", invocation.RunID)
	}
	return r.Append(ctx, invocation, status, errorText)
}

func (r *Recorder) Replay(ctx context.Context, runID string, afterID uint64, limit int) ([]ports.RunEvent, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("run recorder is not configured")
	}
	if strings.TrimSpace(runID) == "" {
		return nil, fmt.Errorf("run id is required")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if hot, complete, err := r.replayHot(ctx, runID, afterID, limit); err == nil && complete {
		return hot, nil
	}
	var rows []eventModel
	if err := r.db.WithContext(ctx).Where("run_id = ? AND id > ?", runID, afterID).Order("id ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("replay agent run events: %w", err)
	}
	events := make([]ports.RunEvent, len(rows))
	for index, row := range rows {
		events[index] = ports.RunEvent{ID: row.ID, RunID: row.RunID, Type: row.Type, Payload: row.Payload, CreatedAt: row.CreatedAt}
	}
	return events, nil
}

// replayHot serves reconnects that are still inside the Redis Stream window.
// It is used only when the stream begins at or before afterID+1; otherwise a
// trimmed stream could hide earlier events and MySQL remains authoritative.
func (r *Recorder) replayHot(ctx context.Context, runID string, afterID uint64, limit int) ([]ports.RunEvent, bool, error) {
	if r.redis == nil {
		return nil, false, nil
	}
	entries, err := r.redis.XRangeN(ctx, r.streamKey(runID), "-", "+", 2048).Result()
	if err != nil && err != redis.Nil {
		return nil, false, err
	}
	if len(entries) == 0 {
		return nil, false, nil
	}
	events := make([]ports.RunEvent, 0, min(limit, len(entries)))
	var firstID uint64
	for _, entry := range entries {
		id, err := strconv.ParseUint(fmt.Sprint(entry.Values["event_id"]), 10, 64)
		if err != nil {
			return nil, false, fmt.Errorf("decode redis stream event id: %w", err)
		}
		if firstID == 0 {
			firstID = id
		}
		if id <= afterID {
			continue
		}
		createdAt, err := time.Parse(time.RFC3339Nano, fmt.Sprint(entry.Values["created_at"]))
		if err != nil {
			return nil, false, fmt.Errorf("decode redis stream event time: %w", err)
		}
		events = append(events, ports.RunEvent{
			ID: id, RunID: runID, Type: fmt.Sprint(entry.Values["type"]),
			Payload: fmt.Sprint(entry.Values["payload"]), CreatedAt: createdAt,
		})
		if len(events) == limit {
			break
		}
	}
	if afterID+1 < firstID {
		return nil, false, nil
	}
	return events, true, nil
}

func (r *Recorder) streamKey(runID string) string { return r.prefix + runID }

func newRunID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", fmt.Errorf("generate run id: %w", err)
	}
	return "run_" + hex.EncodeToString(bytes[:]), nil
}
