package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
	"github.com/google/uuid"
)

const maxUploadBytes int64 = 30 << 20

type CreateVersionInput = domainknowledge.CreateVersionInput

type Repository interface {
	CreateDocumentVersion(context.Context, domainknowledge.CreateVersionInput) (domainknowledge.DocumentVersion, domainknowledge.IngestionJob, error)
}

type ObjectStore interface {
	Put(context.Context, string, io.Reader, int64, string) error
	Move(context.Context, string, string) error
	Delete(context.Context, string) error
}

type JobQueue interface {
	Enqueue(context.Context, string) error
}

type Upload struct {
	DisplayName string
	ContentType string
	Reader      io.Reader
	SizeBytes   int64
	Consent     bool
}

type Service struct {
	repository Repository
	objects    ObjectStore
	queue      JobQueue
}

func NewService(repository Repository, objects ObjectStore, queue JobQueue) (*Service, error) {
	if repository == nil || objects == nil || queue == nil {
		return nil, fmt.Errorf("knowledge repository, object store and queue are required")
	}
	return &Service{repository: repository, objects: objects, queue: queue}, nil
}

func (s *Service) UploadDocument(ctx context.Context, userID, knowledgeBaseID string, upload Upload) (domainknowledge.DocumentVersion, domainknowledge.IngestionJob, error) {
	if !upload.Consent {
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, domainknowledge.ErrConsentRequired
	}
	if !supportedContentType(upload.ContentType) {
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, domainknowledge.ErrUnsupportedDocument
	}
	if upload.Reader == nil || upload.SizeBytes < 1 || upload.SizeBytes > maxUploadBytes {
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, domainknowledge.ErrDocumentTooLarge
	}
	stageKey := "knowledge/staging/" + uuid.NewString()
	hash := sha256.New()
	if err := s.objects.Put(ctx, stageKey, io.TeeReader(upload.Reader, hash), upload.SizeBytes, upload.ContentType); err != nil {
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, err
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	stableKey := fmt.Sprintf("knowledge/%s/%s/%s%s", strings.TrimSpace(userID), strings.TrimSpace(knowledgeBaseID), digest, filepath.Ext(upload.DisplayName))
	version, job, err := s.repository.CreateDocumentVersion(ctx, domainknowledge.CreateVersionInput{UserID: userID, KnowledgeBaseID: knowledgeBaseID, DisplayName: filepath.Base(upload.DisplayName), SHA256: digest, ObjectKey: stableKey, ContentType: upload.ContentType, SizeBytes: upload.SizeBytes})
	if err != nil {
		_ = s.objects.Delete(ctx, stageKey)
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, err
	}
	if err := s.objects.Move(ctx, stageKey, stableKey); err != nil {
		_ = s.objects.Delete(ctx, stageKey)
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, fmt.Errorf("move staged document: %w", err)
	}
	if err := s.queue.Enqueue(ctx, job.ID); err != nil {
		return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, fmt.Errorf("enqueue ingestion job: %w", err)
	}
	return version, job, nil
}

func supportedContentType(contentType string) bool {
	switch strings.ToLower(strings.TrimSpace(contentType)) {
	case "application/pdf", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "text/markdown", "text/x-markdown":
		return true
	default:
		return false
	}
}
