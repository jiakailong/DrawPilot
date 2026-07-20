package knowledge

import "time"

type DocumentStatus string

const (
	DocumentPending  DocumentStatus = "pending"
	DocumentIndexing DocumentStatus = "indexing"
	DocumentReady    DocumentStatus = "ready"
	DocumentFailed   DocumentStatus = "failed"
	DocumentDeleted  DocumentStatus = "deleted"
)

type JobStatus string

const (
	JobPending JobStatus = "pending"
	JobRunning JobStatus = "running"
	JobFailed  JobStatus = "failed"
	JobDone    JobStatus = "done"
)

type KnowledgeBase struct {
	ID        string
	UserID    string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Document struct {
	ID              string
	KnowledgeBaseID string
	UserID          string
	DisplayName     string
	CreatedAt       time.Time
	DeletedAt       *time.Time
}

type DocumentVersion struct {
	ID          string
	DocumentID  string
	Version     int
	ObjectKey   string
	SHA256      string
	ContentType string
	SizeBytes   int64
	Status      DocumentStatus
	ErrorCode   string
	CreatedAt   time.Time
}

type IngestionJob struct {
	ID         string
	VersionID  string
	Status     JobStatus
	Attempts   int
	ErrorCode  string
	CreatedAt  time.Time
	StartedAt  *time.Time
	FinishedAt *time.Time
}

type CreateVersionInput struct {
	UserID          string
	KnowledgeBaseID string
	DisplayName     string
	SHA256          string
	ObjectKey       string
	ContentType     string
	SizeBytes       int64
}

type IngestionSource struct {
	JobID           string
	VersionID       string
	DocumentID      string
	UserID          string
	KnowledgeBaseID string
	DisplayName     string
	ObjectKey       string
	ContentType     string
}

type IndexedChunk struct {
	ID              string
	VersionID       string
	DocumentID      string
	UserID          string
	KnowledgeBaseID string
	Title           string
	Content         string
	ParentContent   string
	Page            int
	HeadingPath     string
	Ordinal         int
	VectorID        string
}
