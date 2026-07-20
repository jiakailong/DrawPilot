package persistence

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"drawpilot/internal/domain/knowledge"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type knowledgeBaseModel struct {
	ID        string `gorm:"primaryKey;size:36"`
	UserID    string `gorm:"uniqueIndex:idx_kb_owner_name;size:36;not null"`
	Name      string `gorm:"uniqueIndex:idx_kb_owner_name;size:128;not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (knowledgeBaseModel) TableName() string { return "knowledge_bases" }

type knowledgeDocumentModel struct {
	ID              string `gorm:"primaryKey;size:36"`
	KnowledgeBaseID string `gorm:"index;size:36;not null"`
	UserID          string `gorm:"index;size:36;not null"`
	DisplayName     string `gorm:"size:255;not null"`
	CreatedAt       time.Time
	DeletedAt       *time.Time `gorm:"index"`
}

func (knowledgeDocumentModel) TableName() string { return "knowledge_documents" }

type knowledgeDocumentVersionModel struct {
	ID          string `gorm:"primaryKey;size:36"`
	DocumentID  string `gorm:"uniqueIndex:idx_document_version;size:36;not null"`
	Version     int    `gorm:"uniqueIndex:idx_document_version;not null"`
	ObjectKey   string `gorm:"size:512;not null"`
	SHA256      string `gorm:"index;size:64;not null"`
	ContentType string `gorm:"size:128;not null"`
	SizeBytes   int64  `gorm:"not null"`
	Status      string `gorm:"index;size:16;not null"`
	ErrorCode   string `gorm:"size:64"`
	CreatedAt   time.Time
}

func (knowledgeDocumentVersionModel) TableName() string { return "knowledge_document_versions" }

type knowledgeIngestionJobModel struct {
	ID         string `gorm:"primaryKey;size:36"`
	VersionID  string `gorm:"uniqueIndex;size:36;not null"`
	Status     string `gorm:"index;size:16;not null"`
	Attempts   int    `gorm:"not null"`
	ErrorCode  string `gorm:"size:64"`
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
}

func (knowledgeIngestionJobModel) TableName() string { return "knowledge_ingestion_jobs" }

type knowledgeChunkModel struct {
	ID              string `gorm:"primaryKey;size:64"`
	VersionID       string `gorm:"index;size:36;not null"`
	DocumentID      string `gorm:"index;size:36;not null"`
	UserID          string `gorm:"index;size:36;not null"`
	KnowledgeBaseID string `gorm:"index;size:36;not null"`
	Title           string `gorm:"type:text;not null"`
	Content         string `gorm:"type:text;not null"`
	ParentContent   string `gorm:"type:text;not null"`
	Page            int    `gorm:"not null"`
	HeadingPath     string `gorm:"size:512"`
	Ordinal         int    `gorm:"not null"`
	VectorID        string `gorm:"uniqueIndex;size:36;not null"`
	CreatedAt       time.Time
}

func (knowledgeChunkModel) TableName() string { return "knowledge_chunks" }

type KnowledgeRepository struct{ db *gorm.DB }

type CreateVersionInput = knowledge.CreateVersionInput

func NewKnowledgeRepository(db *gorm.DB) (*KnowledgeRepository, error) {
	if db == nil {
		return nil, fmt.Errorf("mysql database is required for knowledge repository")
	}
	if err := db.AutoMigrate(&knowledgeBaseModel{}, &knowledgeDocumentModel{}, &knowledgeDocumentVersionModel{}, &knowledgeIngestionJobModel{}, &knowledgeChunkModel{}); err != nil {
		return nil, fmt.Errorf("migrate knowledge tables: %w", err)
	}
	if db.Dialector.Name() == "mysql" {
		// ngram is configured in deployments/mysql/my.cnf. Ignore the duplicate
		// index error so every process can safely run bootstrap migrations.
		_ = db.Exec("ALTER TABLE knowledge_chunks ADD FULLTEXT INDEX idx_knowledge_chunks_fulltext (title, content) WITH PARSER ngram").Error
	}
	return &KnowledgeRepository{db: db}, nil
}

func (r *KnowledgeRepository) LoadIngestionSource(ctx context.Context, jobID string) (knowledge.IngestionSource, error) {
	var row struct {
		JobID           string `gorm:"column:job_id"`
		VersionID       string `gorm:"column:version_id"`
		DocumentID      string `gorm:"column:document_id"`
		UserID          string `gorm:"column:user_id"`
		KnowledgeBaseID string `gorm:"column:knowledge_base_id"`
		DisplayName     string `gorm:"column:display_name"`
		ObjectKey       string `gorm:"column:object_key"`
		ContentType     string `gorm:"column:content_type"`
	}
	err := r.db.WithContext(ctx).Raw(`SELECT j.id AS job_id, j.version_id, v.document_id, d.user_id, d.knowledge_base_id, d.display_name, v.object_key, v.content_type FROM knowledge_ingestion_jobs j JOIN knowledge_document_versions v ON v.id = j.version_id JOIN knowledge_documents d ON d.id = v.document_id WHERE j.id = ? AND j.status IN (?, ?)`, jobID, string(knowledge.JobPending), string(knowledge.JobRunning)).Scan(&row).Error
	if err != nil {
		return knowledge.IngestionSource{}, fmt.Errorf("load ingestion source: %w", err)
	}
	if row.JobID == "" {
		return knowledge.IngestionSource{}, knowledge.ErrNotFound
	}
	return knowledge.IngestionSource{JobID: row.JobID, VersionID: row.VersionID, DocumentID: row.DocumentID, UserID: row.UserID, KnowledgeBaseID: row.KnowledgeBaseID, DisplayName: row.DisplayName, ObjectKey: row.ObjectKey, ContentType: row.ContentType}, nil
}

func (r *KnowledgeRepository) CompleteIngestion(ctx context.Context, jobID string, chunks []knowledge.IndexedChunk) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var job knowledgeIngestionJobModel
		if err := tx.Where("id = ? AND status IN (?, ?)", jobID, string(knowledge.JobPending), string(knowledge.JobRunning)).Take(&job).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return knowledge.ErrNotFound
			}
			return err
		}
		if err := tx.Where("version_id = ?", job.VersionID).Delete(&knowledgeChunkModel{}).Error; err != nil {
			return fmt.Errorf("delete previous chunks: %w", err)
		}
		rows := make([]knowledgeChunkModel, 0, len(chunks))
		for _, chunk := range chunks {
			rows = append(rows, knowledgeChunkModel{ID: chunk.ID, VersionID: chunk.VersionID, DocumentID: chunk.DocumentID, UserID: chunk.UserID, KnowledgeBaseID: chunk.KnowledgeBaseID, Title: chunk.Title, Content: chunk.Content, ParentContent: chunk.ParentContent, Page: chunk.Page, HeadingPath: chunk.HeadingPath, Ordinal: chunk.Ordinal, VectorID: chunk.VectorID})
		}
		if len(rows) > 0 {
			if err := tx.Create(&rows).Error; err != nil {
				return fmt.Errorf("create knowledge chunks: %w", err)
			}
		}
		now := time.Now().UTC()
		if err := tx.Model(&knowledgeDocumentVersionModel{}).Where("id = ?", job.VersionID).Updates(map[string]any{"status": string(knowledge.DocumentReady), "error_code": ""}).Error; err != nil {
			return fmt.Errorf("mark document ready: %w", err)
		}
		if err := tx.Model(&knowledgeIngestionJobModel{}).Where("id = ?", jobID).Updates(map[string]any{"status": string(knowledge.JobDone), "finished_at": now}).Error; err != nil {
			return fmt.Errorf("mark job done: %w", err)
		}
		return nil
	})
}

const maxKnowledgeIngestionAttempts = 3

// RecordFailure increments the durable attempt counter. The first two failures
// return the version/job to pending so a Redis Stream redelivery may retry;
// the third becomes the terminal failed state shown to the user.
func (r *KnowledgeRepository) RecordFailure(ctx context.Context, jobID, errorCode string) (bool, error) {
	retry := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var job knowledgeIngestionJobModel
		if err := tx.Where("id = ? AND status IN (?, ?)", jobID, string(knowledge.JobPending), string(knowledge.JobRunning)).Take(&job).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return knowledge.ErrNotFound
			}
			return err
		}
		attempts := job.Attempts + 1
		now := time.Now().UTC()
		if attempts < maxKnowledgeIngestionAttempts {
			if err := tx.Model(&knowledgeDocumentVersionModel{}).Where("id = ?", job.VersionID).Updates(map[string]any{"status": string(knowledge.DocumentPending), "error_code": errorCode}).Error; err != nil {
				return err
			}
			if err := tx.Model(&knowledgeIngestionJobModel{}).Where("id = ?", jobID).Updates(map[string]any{"status": string(knowledge.JobPending), "error_code": errorCode, "attempts": attempts, "started_at": nil, "finished_at": nil}).Error; err != nil {
				return err
			}
			retry = true
			return nil
		}
		if err := tx.Model(&knowledgeDocumentVersionModel{}).Where("id = ?", job.VersionID).Updates(map[string]any{"status": string(knowledge.DocumentFailed), "error_code": errorCode}).Error; err != nil {
			return err
		}
		return tx.Model(&knowledgeIngestionJobModel{}).Where("id = ?", jobID).Updates(map[string]any{"status": string(knowledge.JobFailed), "error_code": errorCode, "finished_at": now, "attempts": attempts}).Error
	})
	return retry, err
}

// MarkIndexing establishes the visible pending -> indexing transition before
// a worker contacts the remote embedding service. It is idempotent for a
// redelivered running job, but never revives a failed/done job.
func (r *KnowledgeRepository) MarkIndexing(ctx context.Context, jobID string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var job knowledgeIngestionJobModel
		if err := tx.Where("id = ? AND status IN (?, ?)", jobID, string(knowledge.JobPending), string(knowledge.JobRunning)).Take(&job).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return knowledge.ErrNotFound
			}
			return err
		}
		if job.Status == string(knowledge.JobRunning) {
			return nil
		}
		now := time.Now().UTC()
		if err := tx.Model(&knowledgeDocumentVersionModel{}).Where("id = ? AND status = ?", job.VersionID, string(knowledge.DocumentPending)).Update("status", string(knowledge.DocumentIndexing)).Error; err != nil {
			return fmt.Errorf("mark document indexing: %w", err)
		}
		if err := tx.Model(&knowledgeIngestionJobModel{}).Where("id = ? AND status = ?", job.ID, string(knowledge.JobPending)).Updates(map[string]any{"status": string(knowledge.JobRunning), "started_at": now}).Error; err != nil {
			return fmt.Errorf("mark ingestion job running: %w", err)
		}
		return nil
	})
}

func (r *KnowledgeRepository) ListPendingIngestionJobIDs(ctx context.Context, limit int) ([]string, error) {
	if r == nil || r.db == nil {
		return nil, fmt.Errorf("knowledge repository is required")
	}
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	var rows []knowledgeIngestionJobModel
	if err := r.db.WithContext(ctx).Select("id").Where("status = ?", string(knowledge.JobPending)).Order("created_at ASC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list pending ingestion jobs: %w", err)
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids, nil
}

func (r *KnowledgeRepository) CreateKnowledgeBase(ctx context.Context, userID, name string) (knowledge.KnowledgeBase, error) {
	if r == nil || r.db == nil {
		return knowledge.KnowledgeBase{}, fmt.Errorf("knowledge repository is required")
	}
	userID, name = strings.TrimSpace(userID), strings.TrimSpace(name)
	if userID == "" || name == "" || len([]rune(name)) > 128 {
		return knowledge.KnowledgeBase{}, fmt.Errorf("knowledge base owner and a 1-128 character name are required")
	}
	row := knowledgeBaseModel{ID: uuid.NewString(), UserID: userID, Name: name}
	if err := r.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueConstraint(err) {
			return knowledge.KnowledgeBase{}, knowledge.ErrNameTaken
		}
		return knowledge.KnowledgeBase{}, fmt.Errorf("create knowledge base: %w", err)
	}
	return knowledgeBaseFromModel(row), nil
}

func (r *KnowledgeRepository) GetKnowledgeBase(ctx context.Context, userID, knowledgeBaseID string) (knowledge.KnowledgeBase, error) {
	if r == nil || r.db == nil {
		return knowledge.KnowledgeBase{}, fmt.Errorf("knowledge repository is required")
	}
	var row knowledgeBaseModel
	err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", strings.TrimSpace(knowledgeBaseID), strings.TrimSpace(userID)).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return knowledge.KnowledgeBase{}, knowledge.ErrNotFound
	}
	if err != nil {
		return knowledge.KnowledgeBase{}, fmt.Errorf("get knowledge base: %w", err)
	}
	return knowledgeBaseFromModel(row), nil
}

func (r *KnowledgeRepository) ListKnowledgeBases(ctx context.Context, userID string) ([]knowledge.KnowledgeBase, error) {
	var rows []knowledgeBaseModel
	if err := r.db.WithContext(ctx).Where("user_id = ?", strings.TrimSpace(userID)).Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list knowledge bases: %w", err)
	}
	result := make([]knowledge.KnowledgeBase, 0, len(rows))
	for _, row := range rows {
		result = append(result, knowledgeBaseFromModel(row))
	}
	return result, nil
}

func (r *KnowledgeRepository) ListDocumentVersions(ctx context.Context, userID, knowledgeBaseID string) ([]knowledge.DocumentVersion, error) {
	if _, err := r.GetKnowledgeBase(ctx, userID, knowledgeBaseID); err != nil {
		return nil, err
	}
	var rows []knowledgeDocumentVersionModel
	err := r.db.WithContext(ctx).Table("knowledge_document_versions AS v").Select("v.*").Joins("JOIN knowledge_documents AS d ON d.id = v.document_id").Where("d.user_id = ? AND d.knowledge_base_id = ? AND d.deleted_at IS NULL", userID, knowledgeBaseID).Order("v.created_at DESC").Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("list document versions: %w", err)
	}
	result := make([]knowledge.DocumentVersion, 0, len(rows))
	for _, row := range rows {
		result = append(result, documentVersionFromModel(row))
	}
	return result, nil
}

func (r *KnowledgeRepository) DeleteDocument(ctx context.Context, userID, knowledgeBaseID, documentID string) (knowledge.Document, error) {
	var deleted knowledge.Document
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row knowledgeDocumentModel
		if err := tx.Where("id = ? AND user_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", documentID, userID, knowledgeBaseID).Take(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return knowledge.ErrNotFound
			}
			return err
		}
		now := time.Now().UTC()
		if err := tx.Model(&knowledgeDocumentModel{}).Where("id = ?", row.ID).Update("deleted_at", now).Error; err != nil {
			return err
		}
		if err := tx.Model(&knowledgeDocumentVersionModel{}).Where("document_id = ?", row.ID).Update("status", string(knowledge.DocumentDeleted)).Error; err != nil {
			return err
		}
		if err := tx.Where("document_id = ?", row.ID).Delete(&knowledgeChunkModel{}).Error; err != nil {
			return fmt.Errorf("delete document lexical chunks: %w", err)
		}
		deleted = knowledge.Document{ID: row.ID, KnowledgeBaseID: row.KnowledgeBaseID, UserID: row.UserID, DisplayName: row.DisplayName, CreatedAt: row.CreatedAt, DeletedAt: &now}
		return nil
	})
	return deleted, err
}

func (r *KnowledgeRepository) CreateDocumentVersion(ctx context.Context, input knowledge.CreateVersionInput) (knowledge.DocumentVersion, knowledge.IngestionJob, error) {
	if r == nil || r.db == nil {
		return knowledge.DocumentVersion{}, knowledge.IngestionJob{}, fmt.Errorf("knowledge repository is required")
	}
	input.UserID = strings.TrimSpace(input.UserID)
	input.KnowledgeBaseID = strings.TrimSpace(input.KnowledgeBaseID)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	input.SHA256 = strings.TrimSpace(input.SHA256)
	input.ObjectKey = strings.TrimSpace(input.ObjectKey)
	input.ContentType = strings.TrimSpace(input.ContentType)
	if input.UserID == "" || input.KnowledgeBaseID == "" || input.DisplayName == "" || input.SHA256 == "" || input.ObjectKey == "" || input.ContentType == "" || input.SizeBytes < 0 {
		return knowledge.DocumentVersion{}, knowledge.IngestionJob{}, fmt.Errorf("document version input is incomplete")
	}
	var version knowledge.DocumentVersion
	var job knowledge.IngestionJob
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var kb knowledgeBaseModel
		if err := tx.Where("id = ? AND user_id = ?", input.KnowledgeBaseID, input.UserID).Take(&kb).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return knowledge.ErrNotFound
			}
			return err
		}
		var duplicate knowledgeDocumentVersionModel
		err := tx.Table("knowledge_document_versions AS v").Select("v.*").Joins("JOIN knowledge_documents AS d ON d.id = v.document_id").Where("d.user_id = ? AND d.knowledge_base_id = ? AND d.deleted_at IS NULL AND v.sha256 = ?", input.UserID, input.KnowledgeBaseID, input.SHA256).Take(&duplicate).Error
		if err == nil {
			var existingJob knowledgeIngestionJobModel
			if err := tx.Where("version_id = ?", duplicate.ID).Take(&existingJob).Error; err != nil {
				return fmt.Errorf("load duplicate ingestion job: %w", err)
			}
			version, job = documentVersionFromModel(duplicate), ingestionJobFromModel(existingJob)
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("find duplicate document version: %w", err)
		}

		var document knowledgeDocumentModel
		err = tx.Where("user_id = ? AND knowledge_base_id = ? AND display_name = ? AND deleted_at IS NULL", input.UserID, input.KnowledgeBaseID, input.DisplayName).Take(&document).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			document = knowledgeDocumentModel{ID: uuid.NewString(), UserID: input.UserID, KnowledgeBaseID: input.KnowledgeBaseID, DisplayName: input.DisplayName}
			if err := tx.Create(&document).Error; err != nil {
				return fmt.Errorf("create knowledge document: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("find knowledge document: %w", err)
		}
		var latest knowledgeDocumentVersionModel
		nextNumber := 1
		if err := tx.Where("document_id = ?", document.ID).Order("version DESC").Take(&latest).Error; err == nil {
			nextNumber = latest.Version + 1
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("find latest document version: %w", err)
		}
		versionRow := knowledgeDocumentVersionModel{ID: uuid.NewString(), DocumentID: document.ID, Version: nextNumber, ObjectKey: input.ObjectKey, SHA256: input.SHA256, ContentType: input.ContentType, SizeBytes: input.SizeBytes, Status: string(knowledge.DocumentPending)}
		if err := tx.Create(&versionRow).Error; err != nil {
			return fmt.Errorf("create document version: %w", err)
		}
		jobRow := knowledgeIngestionJobModel{ID: uuid.NewString(), VersionID: versionRow.ID, Status: string(knowledge.JobPending)}
		if err := tx.Create(&jobRow).Error; err != nil {
			return fmt.Errorf("create ingestion job: %w", err)
		}
		version, job = documentVersionFromModel(versionRow), ingestionJobFromModel(jobRow)
		return nil
	})
	if err != nil {
		return knowledge.DocumentVersion{}, knowledge.IngestionJob{}, err
	}
	return version, job, nil
}

func knowledgeBaseFromModel(row knowledgeBaseModel) knowledge.KnowledgeBase {
	return knowledge.KnowledgeBase{ID: row.ID, UserID: row.UserID, Name: row.Name, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
}

func documentVersionFromModel(row knowledgeDocumentVersionModel) knowledge.DocumentVersion {
	return knowledge.DocumentVersion{ID: row.ID, DocumentID: row.DocumentID, Version: row.Version, ObjectKey: row.ObjectKey, SHA256: row.SHA256, ContentType: row.ContentType, SizeBytes: row.SizeBytes, Status: knowledge.DocumentStatus(row.Status), ErrorCode: row.ErrorCode, CreatedAt: row.CreatedAt}
}

func ingestionJobFromModel(row knowledgeIngestionJobModel) knowledge.IngestionJob {
	return knowledge.IngestionJob{ID: row.ID, VersionID: row.VersionID, Status: knowledge.JobStatus(row.Status), Attempts: row.Attempts, ErrorCode: row.ErrorCode, CreatedAt: row.CreatedAt, StartedAt: row.StartedAt, FinishedAt: row.FinishedAt}
}
