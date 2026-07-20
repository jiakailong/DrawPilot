package knowledge

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	defaultKnowledgeStream = "drawpilot:knowledge:ingest"
	defaultConsumerGroup   = "drawpilot-indexer"
)

type RedisStreamQueue struct {
	client   *redis.Client
	stream   string
	group    string
	consumer string
}

func NewRedisStreamQueue(client *redis.Client, consumer string) (*RedisStreamQueue, error) {
	if client == nil || strings.TrimSpace(consumer) == "" {
		return nil, fmt.Errorf("redis client and consumer name are required")
	}
	return &RedisStreamQueue{client: client, stream: defaultKnowledgeStream, group: defaultConsumerGroup, consumer: strings.TrimSpace(consumer)}, nil
}

func (q *RedisStreamQueue) Enqueue(ctx context.Context, jobID string) error {
	if q == nil || q.client == nil || strings.TrimSpace(jobID) == "" {
		return fmt.Errorf("redis knowledge queue and job id are required")
	}
	if err := q.ensureGroup(ctx); err != nil {
		return err
	}
	if err := q.client.XAdd(ctx, &redis.XAddArgs{Stream: q.stream, Values: map[string]any{"job_id": jobID}}).Err(); err != nil {
		return fmt.Errorf("enqueue ingestion job: %w", err)
	}
	return nil
}

func (q *RedisStreamQueue) Receive(ctx context.Context) (QueueMessage, error) {
	if q == nil || q.client == nil {
		return QueueMessage{}, fmt.Errorf("redis knowledge queue is required")
	}
	if err := q.ensureGroup(ctx); err != nil {
		return QueueMessage{}, err
	}
	streams, err := q.client.XReadGroup(ctx, &redis.XReadGroupArgs{Group: q.group, Consumer: q.consumer, Streams: []string{q.stream, ">"}, Count: 1, Block: time.Second}).Result()
	if err == redis.Nil {
		return QueueMessage{}, ErrQueueEmpty
	}
	if err != nil {
		return QueueMessage{}, fmt.Errorf("receive ingestion job: %w", err)
	}
	for _, stream := range streams {
		for _, message := range stream.Messages {
			jobID, _ := message.Values["job_id"].(string)
			if strings.TrimSpace(jobID) == "" {
				return QueueMessage{}, fmt.Errorf("knowledge queue message %s has no job_id", message.ID)
			}
			return QueueMessage{ID: message.ID, JobID: jobID}, nil
		}
	}
	return QueueMessage{}, ErrQueueEmpty
}

func (q *RedisStreamQueue) Ack(ctx context.Context, message QueueMessage) error {
	if q == nil || q.client == nil || strings.TrimSpace(message.ID) == "" {
		return fmt.Errorf("redis knowledge queue and message id are required")
	}
	if err := q.client.XAck(ctx, q.stream, q.group, message.ID).Err(); err != nil {
		return fmt.Errorf("acknowledge ingestion job: %w", err)
	}
	return nil
}

// Retry adds a fresh delivery before acknowledging the failed one. A process
// crash between the two operations can create a duplicate, which is safe:
// MarkIndexing/CompleteIngestion are idempotent and stale completed jobs are
// acknowledged by Worker. The durable MySQL attempt count remains authoritative.
func (q *RedisStreamQueue) Retry(ctx context.Context, message QueueMessage) error {
	if q == nil || q.client == nil || strings.TrimSpace(message.ID) == "" || strings.TrimSpace(message.JobID) == "" {
		return fmt.Errorf("redis knowledge queue message is required")
	}
	if err := q.ensureGroup(ctx); err != nil {
		return err
	}
	if err := q.client.XAdd(ctx, &redis.XAddArgs{Stream: q.stream, Values: map[string]any{"job_id": message.JobID}}).Err(); err != nil {
		return fmt.Errorf("retry ingestion job: %w", err)
	}
	if err := q.client.XAck(ctx, q.stream, q.group, message.ID).Err(); err != nil {
		return fmt.Errorf("acknowledge retried ingestion job: %w", err)
	}
	return nil
}

func (q *RedisStreamQueue) ensureGroup(ctx context.Context) error {
	err := q.client.XGroupCreateMkStream(ctx, q.stream, q.group, "0").Err()
	if err != nil && !strings.Contains(strings.ToUpper(err.Error()), "BUSYGROUP") {
		return fmt.Errorf("create knowledge consumer group: %w", err)
	}
	return nil
}
