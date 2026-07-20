package http

import (
	"context"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"strings"
	"testing"

	knowledgeapp "drawpilot/internal/app/knowledge"
	domainauth "drawpilot/internal/domain/auth"
	domainknowledge "drawpilot/internal/domain/knowledge"

	"github.com/gin-gonic/gin"
)

func TestKnowledgeSearchRejectsForeignKnowledgeBaseBeforeRetrieval(t *testing.T) {
	gin.SetMode(gin.TestMode)
	catalog := &knowledgeHandlerCatalog{bases: map[string]domainknowledge.KnowledgeBase{
		"kb-a": {ID: "kb-a", UserID: "user-a", Name: "A 的制度"},
	}}
	retriever := &knowledgeHandlerRetriever{}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		identity, err := domainauth.NewIdentity("user-b", "bob", "user", "session-b", "token-b")
		if err != nil {
			t.Fatal(err)
		}
		SetIdentity(c, identity)
		c.Next()
	})
	RegisterKnowledgeRoutes(router, mustKnowledgeUploadService(t), catalog, retriever, knowledgeHandlerVectors{}, &knowledgeHandlerObjects{})

	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/knowledge-bases/kb-a/search", strings.NewReader(`{"query":"审批流程"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != stdhttp.StatusNotFound {
		t.Fatalf("status=%d body=%s, want 404", response.Code, response.Body.String())
	}
	if retriever.called {
		t.Fatal("retriever must not receive a knowledge base the user does not own")
	}
}

func TestKnowledgeBaseAPIUsesStableCamelCaseDTO(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		identity, err := domainauth.NewIdentity("user-a", "alice", "user", "session-a", "token-a")
		if err != nil {
			t.Fatal(err)
		}
		SetIdentity(c, identity)
		c.Next()
	})
	catalog := &knowledgeHandlerCatalog{}
	RegisterKnowledgeRoutes(router, mustKnowledgeUploadService(t), catalog, &knowledgeHandlerRetriever{}, knowledgeHandlerVectors{}, &knowledgeHandlerObjects{})

	request := httptest.NewRequest(stdhttp.MethodPost, "/api/v1/knowledge-bases", strings.NewReader(`{"name":"流程制度"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != stdhttp.StatusCreated || !strings.Contains(response.Body.String(), `"id":"new"`) || strings.Contains(response.Body.String(), `"ID"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestDeleteKnowledgeDocumentDeletesRawObjectAfterIndexCleanup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	objects := &knowledgeHandlerObjects{}
	catalog := &knowledgeHandlerCatalog{
		bases:    map[string]domainknowledge.KnowledgeBase{"kb-a": {ID: "kb-a", UserID: "user-a"}},
		versions: []domainknowledge.DocumentVersion{{ID: "version-a", DocumentID: "document-a", ObjectKey: "knowledge/user-a/kb-a/policy.md"}},
		deleted:  domainknowledge.Document{ID: "document-a", KnowledgeBaseID: "kb-a", UserID: "user-a"},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		identity, _ := domainauth.NewIdentity("user-a", "alice", "user", "session-a", "token-a")
		SetIdentity(c, identity)
		c.Next()
	})
	RegisterKnowledgeRoutes(router, mustKnowledgeUploadService(t), catalog, &knowledgeHandlerRetriever{}, knowledgeHandlerVectors{}, objects)

	request := httptest.NewRequest(stdhttp.MethodDelete, "/api/v1/knowledge-bases/kb-a/documents/document-a", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != stdhttp.StatusNoContent || len(objects.deleted) != 1 || objects.deleted[0] != "knowledge/user-a/kb-a/policy.md" {
		t.Fatalf("status=%d deleted=%#v body=%s", response.Code, objects.deleted, response.Body.String())
	}
}

type knowledgeHandlerCatalog struct {
	bases    map[string]domainknowledge.KnowledgeBase
	versions []domainknowledge.DocumentVersion
	deleted  domainknowledge.Document
}

func (c *knowledgeHandlerCatalog) CreateKnowledgeBase(_ context.Context, userID, name string) (domainknowledge.KnowledgeBase, error) {
	return domainknowledge.KnowledgeBase{ID: "new", UserID: userID, Name: name}, nil
}

func (c *knowledgeHandlerCatalog) GetKnowledgeBase(_ context.Context, userID, knowledgeBaseID string) (domainknowledge.KnowledgeBase, error) {
	base, ok := c.bases[knowledgeBaseID]
	if !ok || base.UserID != userID {
		return domainknowledge.KnowledgeBase{}, domainknowledge.ErrNotFound
	}
	return base, nil
}

func (c *knowledgeHandlerCatalog) ListKnowledgeBases(context.Context, string) ([]domainknowledge.KnowledgeBase, error) {
	return nil, nil
}

func (c *knowledgeHandlerCatalog) ListDocumentVersions(context.Context, string, string) ([]domainknowledge.DocumentVersion, error) {
	return c.versions, nil
}

func (c *knowledgeHandlerCatalog) DeleteDocument(context.Context, string, string, string) (domainknowledge.Document, error) {
	return c.deleted, nil
}

type knowledgeHandlerRetriever struct{ called bool }

func (r *knowledgeHandlerRetriever) Retrieve(_ context.Context, _ domainknowledge.RetrievalRequest) (domainknowledge.RetrievalResult, error) {
	r.called = true
	return domainknowledge.RetrievalResult{}, nil
}

type knowledgeHandlerVectors struct{}

func (knowledgeHandlerVectors) EnsureCollection(context.Context) error { return nil }
func (knowledgeHandlerVectors) Upsert(context.Context, []domainknowledge.VectorPoint) error {
	return nil
}
func (knowledgeHandlerVectors) Search(context.Context, domainknowledge.Scope, []float32, int) ([]domainknowledge.Candidate, error) {
	return nil, nil
}
func (knowledgeHandlerVectors) DeleteDocument(context.Context, domainknowledge.Scope, string) error {
	return nil
}

func mustKnowledgeUploadService(t *testing.T) *knowledgeapp.Service {
	t.Helper()
	service, err := knowledgeapp.NewService(knowledgeHandlerUploadRepository{}, &knowledgeHandlerObjects{}, knowledgeHandlerQueue{})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return service
}

type knowledgeHandlerUploadRepository struct{}

func (knowledgeHandlerUploadRepository) CreateDocumentVersion(context.Context, domainknowledge.CreateVersionInput) (domainknowledge.DocumentVersion, domainknowledge.IngestionJob, error) {
	return domainknowledge.DocumentVersion{}, domainknowledge.IngestionJob{}, nil
}

type knowledgeHandlerObjects struct{ deleted []string }

func (*knowledgeHandlerObjects) Put(context.Context, string, io.Reader, int64, string) error {
	return nil
}
func (*knowledgeHandlerObjects) Move(context.Context, string, string) error { return nil }
func (o *knowledgeHandlerObjects) Delete(_ context.Context, key string) error {
	o.deleted = append(o.deleted, key)
	return nil
}

type knowledgeHandlerQueue struct{}

func (knowledgeHandlerQueue) Enqueue(context.Context, string) error { return nil }
