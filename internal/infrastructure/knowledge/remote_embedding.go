package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"drawpilot/internal/app/config"
)

const maxEmbeddingBatch = 32

type RemoteEmbedder struct {
	baseURL   string
	apiKey    string
	model     string
	dimension int
	client    *http.Client
}

func NewRemoteEmbedder(cfg config.RemoteEmbeddingConfig, dimension int, client *http.Client) (*RemoteEmbedder, error) {
	if strings.TrimSpace(cfg.BaseURL) == "" || strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.Model) == "" || dimension <= 0 {
		return nil, fmt.Errorf("remote embedding endpoint, api key, model and dimension are required")
	}
	if client == nil {
		client = http.DefaultClient
	}
	return &RemoteEmbedder{baseURL: strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"), apiKey: cfg.APIKey, model: cfg.Model, dimension: dimension, client: client}, nil
}

func (e *RemoteEmbedder) Embed(ctx context.Context, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return [][]float32{}, nil
	}
	result := make([][]float32, 0, len(inputs))
	for start := 0; start < len(inputs); start += maxEmbeddingBatch {
		end := start + maxEmbeddingBatch
		if end > len(inputs) {
			end = len(inputs)
		}
		vectors, err := e.embedBatch(ctx, inputs[start:end])
		if err != nil {
			return nil, err
		}
		result = append(result, vectors...)
	}
	return result, nil
}

func (e *RemoteEmbedder) embedBatch(ctx context.Context, inputs []string) ([][]float32, error) {
	payload, err := json.Marshal(struct {
		Model string   `json:"model"`
		Input []string `json:"input"`
	}{Model: e.model, Input: inputs})
	if err != nil {
		return nil, fmt.Errorf("encode embedding request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointFor(e.baseURL, "embeddings"), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build embedding request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.apiKey)
	response, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embedding request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("embedding upstream status %d", response.StatusCode)
	}
	var decoded struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(decoded.Data) != len(inputs) {
		return nil, fmt.Errorf("embedding upstream returned %d vectors for %d inputs", len(decoded.Data), len(inputs))
	}
	sort.Slice(decoded.Data, func(i, j int) bool { return decoded.Data[i].Index < decoded.Data[j].Index })
	vectors := make([][]float32, len(decoded.Data))
	for index, item := range decoded.Data {
		if item.Index != index || len(item.Embedding) != e.dimension {
			return nil, fmt.Errorf("embedding vector dimension mismatch")
		}
		vectors[index] = append([]float32(nil), item.Embedding...)
	}
	return vectors, nil
}

func endpointFor(baseURL, operation string) string {
	if strings.HasSuffix(baseURL, "/"+operation) {
		return baseURL
	}
	return baseURL + "/v1/" + operation
}
