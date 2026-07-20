package knowledge

import (
	"context"
	"errors"
	"testing"
)

func TestWorkerRetriesTransientFailureAndAcknowledgesOriginalMessage(t *testing.T) {
	queue := &memoryQueue{messages: []string{"job-1"}}
	store := &recordingJobStore{retry: true}
	worker, err := NewWorker(queue, store, failingProcessor{err: errors.New("bad pdf")})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.RunOne(context.Background()); err == nil {
		t.Fatal("RunOne() error = nil, want processor failure")
	}
	if store.failedJobID != "job-1" || !queue.retried || !queue.acknowledged {
		t.Fatalf("failed=%q retried=%v acknowledged=%v", store.failedJobID, queue.retried, queue.acknowledged)
	}
}

func TestWorkerAcknowledgesTerminalIngestionFailure(t *testing.T) {
	queue := &memoryQueue{messages: []string{"job-1"}}
	store := &recordingJobStore{retry: false}
	worker, err := NewWorker(queue, store, failingProcessor{err: errors.New("bad pdf")})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.RunOne(context.Background()); err == nil {
		t.Fatal("RunOne() error = nil, want processor failure")
	}
	if store.failedJobID != "job-1" || queue.retried || !queue.acknowledged {
		t.Fatalf("failed=%q retried=%v acknowledged=%v", store.failedJobID, queue.retried, queue.acknowledged)
	}
}

func TestWorkerMarksJobIndexingBeforeProcessing(t *testing.T) {
	queue := &memoryQueue{messages: []string{"job-1"}}
	store := &recordingJobStore{}
	worker, err := NewWorker(queue, store, successfulProcessor{})
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.RunOne(context.Background()); err != nil {
		t.Fatalf("RunOne() error = %v", err)
	}
	if store.indexingJobID != "job-1" || !queue.acknowledged {
		t.Fatalf("indexing=%q acknowledged=%v", store.indexingJobID, queue.acknowledged)
	}
}

type memoryQueue struct {
	messages     []string
	acknowledged bool
	retried      bool
}

func (q *memoryQueue) Enqueue(context.Context, string) error { return nil }
func (q *memoryQueue) Receive(context.Context) (QueueMessage, error) {
	if len(q.messages) == 0 {
		return QueueMessage{}, ErrQueueEmpty
	}
	message := q.messages[0]
	q.messages = q.messages[1:]
	return QueueMessage{ID: message, JobID: message}, nil
}
func (q *memoryQueue) Ack(context.Context, QueueMessage) error { q.acknowledged = true; return nil }
func (q *memoryQueue) Retry(context.Context, QueueMessage) error {
	q.retried = true
	q.acknowledged = true
	return nil
}

type recordingJobStore struct {
	failedJobID   string
	indexingJobID string
	retry         bool
}

func (s *recordingJobStore) MarkIndexing(_ context.Context, jobID string) error {
	s.indexingJobID = jobID
	return nil
}

func (s *recordingJobStore) RecordFailure(_ context.Context, jobID, _ string) (bool, error) {
	s.failedJobID = jobID
	return s.retry, nil
}

type failingProcessor struct{ err error }

func (p failingProcessor) Process(context.Context, string) error { return p.err }

type successfulProcessor struct{}

func (successfulProcessor) Process(context.Context, string) error { return nil }
