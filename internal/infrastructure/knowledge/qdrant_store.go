package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"drawpilot/internal/app/config"
	domainknowledge "drawpilot/internal/domain/knowledge"
)

// QdrantStore uses Qdrant's documented HTTP API so deployments do not need a
// local vector model or a gRPC sidecar. Every search/delete request constructs
// a user and knowledge-base filter at this boundary.
type QdrantStore struct {
	baseURL, apiKey, collection string
	dimension                   int
	client                      *http.Client
}

func NewQdrantStore(cfg config.QdrantSection, client *http.Client) (*QdrantStore, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" || strings.TrimSpace(cfg.Collection) == "" || cfg.Dimension <= 0 {
		return nil, fmt.Errorf("qdrant endpoint, collection and positive dimension are required")
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &QdrantStore{baseURL: strings.TrimRight(cfg.Endpoint, "/"), apiKey: cfg.APIKey, collection: cfg.Collection, dimension: cfg.Dimension, client: client}, nil
}

func (s *QdrantStore) EnsureCollection(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/collections/"+url.PathEscape(s.collection), nil)
	if err != nil {
		return fmt.Errorf("build qdrant collection request: %w", err)
	}
	if strings.TrimSpace(s.apiKey) != "" {
		request.Header.Set("api-key", s.apiKey)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("check qdrant collection: %w", err)
	}
	response.Body.Close()
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return nil
	}
	if response.StatusCode != http.StatusNotFound {
		return fmt.Errorf("qdrant collection check status %d", response.StatusCode)
	}
	return s.call(ctx, http.MethodPut, "/collections/"+url.PathEscape(s.collection), map[string]any{"vectors": map[string]any{"size": s.dimension, "distance": "Cosine"}}, nil)
}

func (s *QdrantStore) Upsert(ctx context.Context, points []domainknowledge.VectorPoint) error {
	if len(points) == 0 {
		return nil
	}
	encoded := make([]map[string]any, 0, len(points))
	for _, point := range points {
		if strings.TrimSpace(point.ID) == "" || len(point.Vector) != s.dimension {
			return fmt.Errorf("qdrant point id and vector dimension are required")
		}
		encoded = append(encoded, map[string]any{"id": point.ID, "vector": point.Vector, "payload": map[string]any{"user_id": point.UserID, "knowledge_base_id": point.KnowledgeBaseID, "document_id": point.DocumentID, "version_id": point.VersionID, "chunk_id": point.ChunkID, "title": point.Title, "content": point.Content, "page": point.Page, "heading_path": point.HeadingPath}})
	}
	return s.call(ctx, http.MethodPut, "/collections/"+url.PathEscape(s.collection)+"/points?wait=true", map[string]any{"points": encoded}, nil)
}

func (s *QdrantStore) Search(ctx context.Context, scope domainknowledge.Scope, vector []float32, limit int) ([]domainknowledge.Candidate, error) {
	validated, err := domainknowledge.NewScope(scope.UserID, scope.KnowledgeBaseIDs)
	if err != nil {
		return nil, err
	}
	if len(vector) != s.dimension {
		return nil, fmt.Errorf("query vector dimension mismatch")
	}
	if limit <= 0 {
		return []domainknowledge.Candidate{}, nil
	}
	payload := map[string]any{"vector": vector, "limit": limit, "with_payload": true, "filter": qdrantScopeFilter(validated)}
	var response struct {
		Result []struct {
			Score   float64        `json:"score"`
			Payload map[string]any `json:"payload"`
		} `json:"result"`
	}
	if err := s.call(ctx, http.MethodPost, "/collections/"+url.PathEscape(s.collection)+"/points/search", payload, &response); err != nil {
		return nil, err
	}
	candidates := make([]domainknowledge.Candidate, 0, len(response.Result))
	for index, hit := range response.Result {
		candidate := candidateFromPayload(hit.Payload)
		if candidate.ChunkID == "" {
			continue
		}
		candidate.Rank = index + 1
		candidate.Score = hit.Score
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

func (s *QdrantStore) DeleteDocument(ctx context.Context, scope domainknowledge.Scope, documentID string) error {
	validated, err := domainknowledge.NewScope(scope.UserID, scope.KnowledgeBaseIDs)
	if err != nil {
		return err
	}
	filter := qdrantScopeFilter(validated).(map[string]any)
	filter["must"] = append(filter["must"].([]map[string]any), map[string]any{"key": "document_id", "match": map[string]any{"value": strings.TrimSpace(documentID)}})
	return s.call(ctx, http.MethodPost, "/collections/"+url.PathEscape(s.collection)+"/points/delete?wait=true", map[string]any{"filter": filter}, nil)
}

func (s *QdrantStore) call(ctx context.Context, method, path string, body any, target any) error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode qdrant request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("build qdrant request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(s.apiKey) != "" {
		req.Header.Set("api-key", s.apiKey)
	}
	response, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("qdrant request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return fmt.Errorf("qdrant upstream status %d", response.StatusCode)
	}
	if target != nil {
		if err := json.NewDecoder(io.LimitReader(response.Body, 32<<20)).Decode(target); err != nil {
			return fmt.Errorf("decode qdrant response: %w", err)
		}
	}
	return nil
}

func qdrantScopeFilter(scope domainknowledge.Scope) any {
	must := []map[string]any{{"key": "user_id", "match": map[string]any{"value": scope.UserID}}}
	if len(scope.KnowledgeBaseIDs) == 1 {
		must = append(must, map[string]any{"key": "knowledge_base_id", "match": map[string]any{"value": scope.KnowledgeBaseIDs[0]}})
	} else if len(scope.KnowledgeBaseIDs) > 1 {
		must = append(must, map[string]any{"key": "knowledge_base_id", "match": map[string]any{"any": scope.KnowledgeBaseIDs}})
	}
	return map[string]any{"must": must}
}

func candidateFromPayload(payload map[string]any) domainknowledge.Candidate {
	stringValue := func(key string) string { value, _ := payload[key].(string); return value }
	intValue := func(key string) int { value, _ := payload[key].(float64); return int(value) }
	return domainknowledge.Candidate{ChunkID: stringValue("chunk_id"), DocumentID: stringValue("document_id"), KnowledgeBaseID: stringValue("knowledge_base_id"), Title: stringValue("title"), Content: stringValue("content"), Page: intValue("page"), HeadingPath: stringValue("heading_path")}
}
