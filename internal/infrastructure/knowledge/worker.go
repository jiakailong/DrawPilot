package knowledge

import (
	"context"
	"errors"
	"fmt"

	domainknowledge "drawpilot/internal/domain/knowledge"
)

var ErrQueueEmpty = errors.New("knowledge ingestion queue is empty")

type Queue interface {
	Enqueue(context.Context, string) error
	Receive(context.Context) (QueueMessage, error)
	Ack(context.Context, QueueMessage) error
	Retry(context.Context, QueueMessage) error
}

type QueueMessage struct {
	ID    string
	JobID string
}

type JobStore interface {
	MarkIndexing(context.Context, string) error
	// RecordFailure increments the durable attempt count. retry is true only
	// while the job remains eligible for another delivery.
	RecordFailure(context.Context, string, string) (retry bool, err error)
}

type IngestionProcessor interface {
	Process(context.Context, string) error
}

type Worker struct {
	queue     Queue
	store     JobStore
	processor IngestionProcessor
}

func NewWorker(queue Queue, store JobStore, processor IngestionProcessor) (*Worker, error) {
	if queue == nil || store == nil || processor == nil {
		return nil, fmt.Errorf("queue, job store and processor are required")
	}
	return &Worker{queue: queue, store: store, processor: processor}, nil
}

// RunOne acknowledges a fully indexed job and uses a bounded, durable retry
// path for transient failures. The Queue implementation atomically-ish adds a
// new delivery before it acknowledges the old Redis Stream message; MySQL is
// the source of truth for the three-attempt limit.
func (w *Worker) RunOne(ctx context.Context) error {
	message, err := w.queue.Receive(ctx)
	if err != nil {
		return err
	}
	if err := w.store.MarkIndexing(ctx, message.JobID); err != nil {
		if errors.Is(err, domainknowledge.ErrNotFound) {
			// A duplicate requeue can arrive after another consumer has already
			// completed or deleted the durable job. It is safe to discard.
			return w.queue.Ack(ctx, message)
		}
		return fmt.Errorf("mark ingestion job %s indexing: %w", message.JobID, err)
	}
	if err := w.processor.Process(ctx, message.JobID); err != nil {
		if errors.Is(err, domainknowledge.ErrNotFound) {
			return w.queue.Ack(ctx, message)
		}
		retry, recordErr := w.store.RecordFailure(ctx, message.JobID, "ingestion_failed")
		if recordErr != nil {
			return fmt.Errorf("process ingestion job: %w; record failed attempt: %v", err, recordErr)
		}
		if retry {
			if retryErr := w.queue.Retry(ctx, message); retryErr != nil {
				return fmt.Errorf("process ingestion job: %w; retry message: %v", err, retryErr)
			}
			return fmt.Errorf("process ingestion job %s: %w (retry scheduled)", message.JobID, err)
		}
		if ackErr := w.queue.Ack(ctx, message); ackErr != nil {
			return fmt.Errorf("process ingestion job: %w; acknowledge terminal failure: %v", err, ackErr)
		}
		return fmt.Errorf("process ingestion job %s: %w", message.JobID, err)
	}
	if err := w.queue.Ack(ctx, message); err != nil {
		return fmt.Errorf("acknowledge ingestion job %s: %w", message.JobID, err)
	}
	return nil
}
