package knowledge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"drawpilot/internal/app/config"
	domainknowledge "drawpilot/internal/domain/knowledge"
)

func TestHybridRetrieverFiltersBothStoresByAuthenticatedScopeAndReranks(t *testing.T) {
	vector := &fakeVectorStore{candidates: []domainknowledge.Candidate{{ChunkID: "shared", Rank: 1, Title: "制度", Content: "审批需要主管确认", KnowledgeBaseID: "kb1"}}}
	lexical := &fakeLexicalStore{candidates: []domainknowledge.Candidate{{ChunkID: "shared", Rank: 1, Title: "制度", Content: "审批需要主管确认", KnowledgeBaseID: "kb1"}}}
	retriever, err := NewHybridRetriever(fakeEmbedder{}, lexical, vector, fixedReranker(0.9))
	if err != nil {
		t.Fatal(err)
	}
	scope, _ := domainknowledge.NewScope("u1", []string{"kb1"})
	result, err := retriever.Retrieve(context.Background(), domainknowledge.RetrievalRequest{Scope: scope, Query: "审批条件", Limit: 6})
	if err != nil || len(result.Evidence) != 1 || result.Metrics.DenseCandidates != 1 || result.Metrics.LexicalCandidates != 1 || result.Metrics.RRFCandidates != 1 || result.Metrics.RerankedCandidates != 1 || vector.lastScope.UserID != "u1" || lexical.lastScope.UserID != "u1" {
		t.Fatalf("Retrieve() result=%+v err=%v vectorScope=%+v lexicalScope=%+v", result, err, vector.lastScope, lexical.lastScope)
	}
}

func TestRemoteEmbeddingRejectsDimensionMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"data":[{"index":0,"embedding":[1,2]}]}`))
	}))
	defer server.Close()
	embedder, err := NewRemoteEmbedder(config.RemoteEmbeddingConfig{BaseURL: server.URL, APIKey: "secret", Model: "bge"}, 3, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := embedder.Embed(context.Background(), []string{"confidential approval policy"}); err == nil || strings.Contains(fmt.Sprint(err), "confidential approval policy") {
		t.Fatalf("Embed() error = %v, want safe dimension mismatch", err)
	}
}

func TestHybridRetrieverReturnsNoEvidenceBelowRerankThreshold(t *testing.T) {
	scope, _ := domainknowledge.NewScope("u1", []string{"kb1"})
	retriever, err := NewHybridRetriever(fakeEmbedder{}, &fakeLexicalStore{candidates: []domainknowledge.Candidate{{ChunkID: "a", Content: "审批", KnowledgeBaseID: "kb1"}}}, &fakeVectorStore{candidates: []domainknowledge.Candidate{{ChunkID: "a", Content: "审批", KnowledgeBaseID: "kb1"}}}, fixedReranker(0.01))
	if err != nil {
		t.Fatal(err)
	}
	result, err := retriever.Retrieve(context.Background(), domainknowledge.RetrievalRequest{Scope: scope, Query: "审批", Limit: 6})
	if err != nil || !result.NoEvidence || len(result.Evidence) != 0 {
		t.Fatalf("Retrieve() result=%+v err=%v", result, err)
	}
}

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(context.Context, []string) ([][]float32, error) {
	return [][]float32{{1, 2, 3}}, nil
}

type fakeVectorStore struct {
	candidates []domainknowledge.Candidate
	lastScope  domainknowledge.Scope
	upserted   []domainknowledge.VectorPoint
}

func (*fakeVectorStore) EnsureCollection(context.Context) error { return nil }
func (s *fakeVectorStore) Upsert(_ context.Context, points []domainknowledge.VectorPoint) error {
	s.upserted = append(s.upserted, points...)
	return nil
}
func (s *fakeVectorStore) Search(_ context.Context, scope domainknowledge.Scope, _ []float32, _ int) ([]domainknowledge.Candidate, error) {
	s.lastScope = scope
	return s.candidates, nil
}
func (*fakeVectorStore) DeleteDocument(context.Context, domainknowledge.Scope, string) error {
	return nil
}

type fakeLexicalStore struct {
	candidates []domainknowledge.Candidate
	lastScope  domainknowledge.Scope
}

func (s *fakeLexicalStore) Search(_ context.Context, scope domainknowledge.Scope, _ string, _ int) ([]domainknowledge.Candidate, error) {
	s.lastScope = scope
	return s.candidates, nil
}

type fixedReranker float64

func (r fixedReranker) Rerank(_ context.Context, _ string, candidates []domainknowledge.Candidate) ([]float64, error) {
	values := make([]float64, len(candidates))
	for i := range values {
		values[i] = float64(r)
	}
	return values, nil
}
