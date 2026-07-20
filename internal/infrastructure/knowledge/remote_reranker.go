package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"drawpilot/internal/app/config"
	domainknowledge "drawpilot/internal/domain/knowledge"
)

type RemoteReranker struct {
	baseURL, apiKey, model string
	client                 *http.Client
}

func NewRemoteReranker(cfg config.RemoteRerankerConfig, client *http.Client) (*RemoteReranker, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("remote reranker endpoint, api key and model are required")
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &RemoteReranker{baseURL: strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"), apiKey: cfg.APIKey, model: cfg.Model, client: client}, nil
}

func (r *RemoteReranker) Rerank(ctx context.Context, query string, candidates []domainknowledge.Candidate) ([]float64, error) {
	if len(candidates) == 0 {
		return []float64{}, nil
	}
	documents := make([]string, len(candidates))
	for i := range candidates {
		documents[i] = candidates[i].Content
	}
	payload, err := json.Marshal(struct {
		Model     string   `json:"model"`
		Query     string   `json:"query"`
		Documents []string `json:"documents"`
	}{Model: r.model, Query: query, Documents: documents})
	if err != nil {
		return nil, fmt.Errorf("encode rerank request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointFor(r.baseURL, "rerank"), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build rerank request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.apiKey)
	response, err := r.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("rerank upstream status %d", response.StatusCode)
	}
	var decoded struct {
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode rerank response: %w", err)
	}
	if len(decoded.Results) != len(candidates) {
		return nil, fmt.Errorf("rerank upstream returned %d scores for %d candidates", len(decoded.Results), len(candidates))
	}
	scores := make([]float64, len(candidates))
	for _, result := range decoded.Results {
		if result.Index < 0 || result.Index >= len(scores) {
			return nil, fmt.Errorf("rerank response index out of range")
		}
		scores[result.Index] = result.RelevanceScore
	}
	return scores, nil
}
