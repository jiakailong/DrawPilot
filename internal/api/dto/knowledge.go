package dto

import "time"

type KnowledgeBaseResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type DocumentVersionResponse struct {
	ID          string    `json:"id"`
	DocumentID  string    `json:"documentId"`
	Version     int       `json:"version"`
	ContentType string    `json:"contentType"`
	SizeBytes   int64     `json:"sizeBytes"`
	Status      string    `json:"status"`
	ErrorCode   string    `json:"errorCode,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

type KnowledgeEvidenceResponse struct {
	Citation string  `json:"citation"`
	Content  string  `json:"content"`
	Score    float64 `json:"score"`
}

type KnowledgeSearchResponse struct {
	Evidence   []KnowledgeEvidenceResponse `json:"evidence"`
	NoEvidence bool                        `json:"noEvidence"`
}
