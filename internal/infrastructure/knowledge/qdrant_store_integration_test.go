package knowledge

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"drawpilot/internal/app/config"
	domainknowledge "drawpilot/internal/domain/knowledge"
	"github.com/google/uuid"
)

// TestQdrantStoreIntegrationScopeFilters runs only when an explicitly opted-in
// local Qdrant is available. It validates the production HTTP adapter against
// a real Qdrant API without using an embedding or reranker provider.
func TestQdrantStoreIntegrationScopeFilters(t *testing.T) {
	if os.Getenv("QDRANT_INTEGRATION") != "1" {
		t.Skip("set QDRANT_INTEGRATION=1 to run against a local Qdrant instance")
	}
	endpoint := strings.TrimSpace(os.Getenv("QDRANT_INTEGRATION_ENDPOINT"))
	if endpoint == "" {
		endpoint = "http://127.0.0.1:16333"
	}
	collection := "drawpilot_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	store, err := NewQdrantStore(config.QdrantSection{Endpoint: endpoint, Collection: collection, Dimension: 4}, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		request, requestErr := http.NewRequestWithContext(context.Background(), http.MethodDelete, endpoint+"/collections/"+collection, nil)
		if requestErr == nil {
			response, doErr := http.DefaultClient.Do(request)
			if doErr == nil {
				response.Body.Close()
			}
		}
	})
	ctx := context.Background()
	if err := store.EnsureCollection(ctx); err != nil {
		t.Fatalf("EnsureCollection() error = %v", err)
	}
	if err := store.Upsert(ctx, []domainknowledge.VectorPoint{
		{ID: uuid.NewString(), UserID: "user-a", KnowledgeBaseID: "kb-a", DocumentID: "doc-a", VersionID: "v-a", ChunkID: "chunk-a", Title: "A", Content: "only user a / kb a", Vector: []float32{1, 0, 0, 0}},
		{ID: uuid.NewString(), UserID: "user-a", KnowledgeBaseID: "kb-b", DocumentID: "doc-b", VersionID: "v-b", ChunkID: "chunk-b", Title: "B", Content: "user a other base", Vector: []float32{1, 0, 0, 0}},
		{ID: uuid.NewString(), UserID: "user-b", KnowledgeBaseID: "kb-a", DocumentID: "doc-c", VersionID: "v-c", ChunkID: "chunk-c", Title: "C", Content: "another user", Vector: []float32{1, 0, 0, 0}},
	}); err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	scope, err := domainknowledge.NewScope("user-a", []string{"kb-a"})
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := store.Search(ctx, scope, []float32{1, 0, 0, 0}, 10)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(candidates) != 1 || candidates[0].ChunkID != "chunk-a" || candidates[0].DocumentID != "doc-a" {
		t.Fatalf("Search() candidates = %#v, want only user-a/kb-a", candidates)
	}
	if err := store.DeleteDocument(ctx, scope, "doc-a"); err != nil {
		t.Fatalf("DeleteDocument() error = %v", err)
	}
	candidates, err = store.Search(ctx, scope, []float32{1, 0, 0, 0}, 10)
	if err != nil {
		t.Fatalf("Search() after delete error = %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("Search() after delete candidates = %#v, want none", candidates)
	}
}
