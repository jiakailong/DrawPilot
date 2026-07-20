package knowledge

import (
	"fmt"
	"sort"
	"strings"
)

type Scope struct {
	UserID           string
	KnowledgeBaseIDs []string
}

func NewScope(userID string, knowledgeBaseIDs []string) (Scope, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return Scope{}, fmt.Errorf("knowledge scope user id is required")
	}
	ids := make([]string, 0, len(knowledgeBaseIDs))
	seen := make(map[string]struct{}, len(knowledgeBaseIDs))
	for _, raw := range knowledgeBaseIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return Scope{}, fmt.Errorf("knowledge scope cannot contain a blank knowledge base id")
		}
		if _, exists := seen[id]; exists {
			return Scope{}, fmt.Errorf("knowledge scope contains duplicate knowledge base id %q", id)
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return Scope{UserID: userID, KnowledgeBaseIDs: ids}, nil
}

type Candidate struct {
	ChunkID         string
	DocumentID      string
	KnowledgeBaseID string
	Title           string
	Content         string
	Page            int
	HeadingPath     string
	Rank            int
	Score           float64
}

type Evidence struct {
	Candidate
	Citation    string
	RerankScore float64
}

type RetrievalRequest struct {
	Scope Scope
	Query string
	Limit int
}

type RetrievalResult struct {
	Evidence   []Evidence
	NoEvidence bool
	Metrics    RetrievalMetrics
}

// RetrievalMetrics is safe to persist in run audit. It contains counts only,
// never the user query or private chunk content.
type RetrievalMetrics struct {
	DenseCandidates    int
	LexicalCandidates  int
	RRFCandidates      int
	RerankedCandidates int
}

type VectorPoint struct {
	ID              string
	VersionID       string
	UserID          string
	KnowledgeBaseID string
	DocumentID      string
	ChunkID         string
	Title           string
	Content         string
	Page            int
	HeadingPath     string
	Vector          []float32
}
