package persistence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"drawpilot/internal/domain/execution"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// canvasStateModel is the durable canonical canvas snapshot. The state JSON,
// logical version and canvas revision are updated in one database transaction
// so independent ReAct and Plan-Execute-Replan workers share the same CAS
// boundary across processes.
type canvasStateModel struct {
	SessionKey     string `gorm:"primaryKey;size:255"`
	Version        uint64 `gorm:"not null"`
	CanvasRevision uint64 `gorm:"not null"`
	StateJSON      []byte `gorm:"type:json;not null"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (canvasStateModel) TableName() string { return "canvas_session_states" }

// CanvasStateStore implements drawing.StateStore without coupling the
// persistence package to the application layer. Bootstrap selects it whenever
// MySQL is available; the existing in-memory store remains the local fallback.
type CanvasStateStore struct{ db *gorm.DB }

func NewCanvasStateStore(db *gorm.DB) (*CanvasStateStore, error) {
	if db == nil {
		return nil, fmt.Errorf("mysql database is required for canvas state store")
	}
	if err := db.AutoMigrate(&canvasStateModel{}); err != nil {
		return nil, fmt.Errorf("migrate canvas session states: %w", err)
	}
	return &CanvasStateStore{db: db}, nil
}

func (s *CanvasStateStore) Load(ctx context.Context, key string) (execution.Snapshot, error) {
	if s == nil || s.db == nil {
		return execution.Snapshot{}, fmt.Errorf("canvas state store is required")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return execution.Snapshot{}, fmt.Errorf("canvas session key is required")
	}
	if err := ctx.Err(); err != nil {
		return execution.Snapshot{}, err
	}
	var row canvasStateModel
	err := s.db.WithContext(ctx).Where("session_key = ?", key).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return execution.Snapshot{State: map[string]any{}}, nil
	}
	if err != nil {
		return execution.Snapshot{}, fmt.Errorf("load canvas state: %w", err)
	}
	return decodeCanvasSnapshot(row)
}

func (s *CanvasStateStore) Apply(ctx context.Context, key string, expectedVersion uint64, patches []execution.StatePatch) (execution.Snapshot, error) {
	if s == nil || s.db == nil {
		return execution.Snapshot{}, fmt.Errorf("canvas state store is required")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return execution.Snapshot{}, fmt.Errorf("canvas session key is required")
	}
	if err := ctx.Err(); err != nil {
		return execution.Snapshot{}, err
	}

	var committed execution.Snapshot
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row canvasStateModel
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("session_key = ?", key).Take(&row).Error
		newRow := errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && !newRow {
			return fmt.Errorf("lock canvas state: %w", err)
		}
		if newRow {
			if expectedVersion != 0 {
				return fmt.Errorf("%w: expected %d, current 0", execution.ErrStateVersionConflict, expectedVersion)
			}
			row = canvasStateModel{SessionKey: key, StateJSON: []byte("{}")}
		} else if row.Version != expectedVersion {
			return fmt.Errorf("%w: expected %d, current %d", execution.ErrStateVersionConflict, expectedVersion, row.Version)
		}

		current, err := decodeCanvasSnapshot(row)
		if err != nil {
			return err
		}
		next, err := applyCanvasPatches(current, patches)
		if err != nil {
			return err
		}
		next.Version = current.Version + 1
		encoded, err := json.Marshal(next.State)
		if err != nil {
			return fmt.Errorf("encode canvas state: %w", err)
		}
		row.Version = next.Version
		row.CanvasRevision = next.CanvasRevision
		row.StateJSON = encoded
		if newRow {
			if err := tx.Create(&row).Error; err != nil {
				return mapCanvasCreateError(err, expectedVersion)
			}
		} else if err := tx.Save(&row).Error; err != nil {
			return fmt.Errorf("update canvas state: %w", err)
		}
		committed = cloneCanvasSnapshot(next)
		return nil
	})
	if err != nil {
		return execution.Snapshot{}, err
	}
	return committed, nil
}

func mapCanvasCreateError(err error, expectedVersion uint64) error {
	// A concurrent first writer can race before either transaction sees a row.
	// Convert its duplicate-key result to the same retryable CAS conflict as an
	// ordinary stale version; callers never need to inspect vendor error text.
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "duplicate") || strings.Contains(lower, "unique") {
		return fmt.Errorf("%w: expected %d, current changed concurrently", execution.ErrStateVersionConflict, expectedVersion)
	}
	return fmt.Errorf("create canvas state: %w", err)
}

func decodeCanvasSnapshot(row canvasStateModel) (execution.Snapshot, error) {
	state := map[string]any{}
	if len(row.StateJSON) > 0 {
		if err := json.Unmarshal(row.StateJSON, &state); err != nil {
			return execution.Snapshot{}, fmt.Errorf("decode canvas state: %w", err)
		}
	}
	return execution.Snapshot{Version: row.Version, CanvasRevision: row.CanvasRevision, State: state}, nil
}

func applyCanvasPatches(current execution.Snapshot, patches []execution.StatePatch) (execution.Snapshot, error) {
	next := cloneCanvasSnapshot(current)
	for _, patch := range patches {
		if patch.Namespace != execution.NamespaceCanonical && patch.Namespace != execution.NamespaceUser {
			return execution.Snapshot{}, fmt.Errorf("cannot commit patch namespace %q", patch.Namespace)
		}
		for field, value := range patch.Values {
			next.State[field] = cloneCanvasValue(value)
		}
	}
	if candidate, ok := next.State["canvas_revision"]; ok {
		revision, err := canvasStateUint64(candidate)
		if err != nil {
			return execution.Snapshot{}, fmt.Errorf("canvas_revision: %w", err)
		}
		if revision < current.CanvasRevision {
			return execution.Snapshot{}, fmt.Errorf("canvas_revision cannot move backwards from %d to %d", current.CanvasRevision, revision)
		}
		next.CanvasRevision = revision
	}
	return next, nil
}

func canvasStateUint64(value any) (uint64, error) {
	switch typed := value.(type) {
	case uint64:
		return typed, nil
	case uint:
		return uint64(typed), nil
	case int:
		if typed >= 0 {
			return uint64(typed), nil
		}
	case int64:
		if typed >= 0 {
			return uint64(typed), nil
		}
	case float64:
		if typed >= 0 && typed == float64(uint64(typed)) {
			return uint64(typed), nil
		}
	case json.Number:
		parsed, err := strconv.ParseUint(string(typed), 10, 64)
		if err == nil {
			return parsed, nil
		}
	}
	return 0, fmt.Errorf("must be a non-negative integer, got %T", value)
}

func cloneCanvasSnapshot(snapshot execution.Snapshot) execution.Snapshot {
	return execution.Snapshot{Version: snapshot.Version, CanvasRevision: snapshot.CanvasRevision, State: cloneCanvasState(snapshot.State)}
}

func cloneCanvasState(state map[string]any) map[string]any {
	if len(state) == 0 {
		return map[string]any{}
	}
	result := make(map[string]any, len(state))
	for key, value := range state {
		result[key] = cloneCanvasValue(value)
	}
	return result
}

func cloneCanvasValue(value any) any {
	if value == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var copied any
	if err := json.Unmarshal(raw, &copied); err != nil {
		return value
	}
	return copied
}
