package http

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"drawpilot/internal/api/dto"
	"drawpilot/internal/api/response"
	knowledgeapp "drawpilot/internal/app/knowledge"
	domainknowledge "drawpilot/internal/domain/knowledge"
	"drawpilot/pkg/types"
	"github.com/gin-gonic/gin"
)

type KnowledgeCatalog interface {
	CreateKnowledgeBase(context.Context, string, string) (domainknowledge.KnowledgeBase, error)
	GetKnowledgeBase(context.Context, string, string) (domainknowledge.KnowledgeBase, error)
	ListKnowledgeBases(context.Context, string) ([]domainknowledge.KnowledgeBase, error)
	ListDocumentVersions(context.Context, string, string) ([]domainknowledge.DocumentVersion, error)
	DeleteDocument(context.Context, string, string, string) (domainknowledge.Document, error)
}

func RegisterKnowledgeRoutes(router gin.IRouter, uploads *knowledgeapp.Service, catalog KnowledgeCatalog, retriever domainknowledge.Retriever, vectors domainknowledge.VectorStore, objects knowledgeapp.ObjectStore) {
	if router == nil || uploads == nil || catalog == nil || retriever == nil || vectors == nil || objects == nil {
		return
	}
	group := router.Group("/api/v1/knowledge-bases")
	group.POST("", createKnowledgeBase(catalog))
	group.GET("", listKnowledgeBases(catalog))
	group.POST("/:id/documents", uploadKnowledgeDocument(uploads))
	group.GET("/:id/documents", listKnowledgeDocuments(catalog))
	group.DELETE("/:id/documents/:documentID", deleteKnowledgeDocument(catalog, vectors, objects))
	group.POST("/:id/search", searchKnowledge(catalog, retriever))
}

func createKnowledgeBase(catalog KnowledgeCatalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		var request struct {
			Name string `json:"name"`
		}
		if err := c.ShouldBindJSON(&request); err != nil {
			writeKnowledgeError(c, http.StatusBadRequest, types.CodeIllegalParameter, err)
			return
		}
		kb, err := catalog.CreateKnowledgeBase(c.Request.Context(), identity.UserID, request.Name)
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		c.JSON(http.StatusCreated, response.Success(toKnowledgeBaseResponse(kb)))
	}
}
func listKnowledgeBases(catalog KnowledgeCatalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		bases, err := catalog.ListKnowledgeBases(c.Request.Context(), identity.UserID)
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(toKnowledgeBaseResponses(bases)))
	}
}
func listKnowledgeDocuments(catalog KnowledgeCatalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		versions, err := catalog.ListDocumentVersions(c.Request.Context(), identity.UserID, c.Param("id"))
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(toDocumentVersionResponses(versions)))
	}
}
func uploadKnowledgeDocument(service *knowledgeapp.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 30<<20)
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			writeKnowledgeError(c, http.StatusBadRequest, types.CodeIllegalParameter, err)
			return
		}
		defer file.Close()
		contentType, reader, err := classifyUpload(header, file)
		if err != nil {
			writeKnowledgeError(c, http.StatusBadRequest, types.CodeIllegalParameter, err)
			return
		}
		consent := strings.EqualFold(c.PostForm("consent"), "true")
		version, _, err := service.UploadDocument(c.Request.Context(), identity.UserID, c.Param("id"), knowledgeapp.Upload{DisplayName: header.Filename, ContentType: contentType, Reader: reader, SizeBytes: header.Size, Consent: consent})
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		c.JSON(http.StatusAccepted, response.Success(toDocumentVersionResponse(version)))
	}
}
func searchKnowledge(catalog KnowledgeCatalog, retriever domainknowledge.Retriever) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		if _, err := catalog.GetKnowledgeBase(c.Request.Context(), identity.UserID, c.Param("id")); err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		var request struct {
			Query string `json:"query"`
		}
		if err := c.ShouldBindJSON(&request); err != nil {
			writeKnowledgeError(c, http.StatusBadRequest, types.CodeIllegalParameter, err)
			return
		}
		scope, err := domainknowledge.NewScope(identity.UserID, []string{c.Param("id")})
		if err != nil {
			writeKnowledgeError(c, http.StatusBadRequest, types.CodeIllegalParameter, err)
			return
		}
		result, err := retriever.Retrieve(c.Request.Context(), domainknowledge.RetrievalRequest{Scope: scope, Query: request.Query, Limit: 6})
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		c.JSON(http.StatusOK, response.Success(toKnowledgeSearchResponse(result)))
	}
}
func deleteKnowledgeDocument(catalog KnowledgeCatalog, vectors domainknowledge.VectorStore, objects knowledgeapp.ObjectStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		identity, ok := IdentityFromContext(c)
		if !ok {
			abortUnauthorized(c)
			return
		}
		versions, err := catalog.ListDocumentVersions(c.Request.Context(), identity.UserID, c.Param("id"))
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		document, err := catalog.DeleteDocument(c.Request.Context(), identity.UserID, c.Param("id"), c.Param("documentID"))
		if err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		scope, _ := domainknowledge.NewScope(identity.UserID, []string{document.KnowledgeBaseID})
		if err := vectors.DeleteDocument(c.Request.Context(), scope, document.ID); err != nil {
			writeKnowledgeDomainError(c, err)
			return
		}
		for _, version := range versions {
			if version.DocumentID == document.ID && strings.TrimSpace(version.ObjectKey) != "" {
				if err := objects.Delete(c.Request.Context(), version.ObjectKey); err != nil {
					writeKnowledgeDomainError(c, err)
					return
				}
			}
		}
		c.Status(http.StatusNoContent)
	}
}

func classifyUpload(header *multipart.FileHeader, file multipart.File) (string, io.Reader, error) {
	prefix := make([]byte, 512)
	count, err := file.Read(prefix)
	if err != nil && err != io.EOF {
		return "", nil, err
	}
	prefix = prefix[:count]
	reader := io.MultiReader(bytes.NewReader(prefix), file)
	extension := strings.ToLower(filepath.Ext(header.Filename))
	switch extension {
	case ".pdf":
		if !bytes.HasPrefix(prefix, []byte("%PDF-")) {
			return "", nil, errors.New("invalid PDF signature")
		}
		return "application/pdf", reader, nil
	case ".docx":
		if !bytes.HasPrefix(prefix, []byte("PK")) {
			return "", nil, errors.New("invalid DOCX signature")
		}
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", reader, nil
	case ".md", ".markdown":
		if !utf8.Valid(prefix) {
			return "", nil, errors.New("markdown must be UTF-8")
		}
		return "text/markdown", reader, nil
	default:
		return "", nil, errors.New("only PDF, DOCX and Markdown are supported")
	}
}
func writeKnowledgeDomainError(c *gin.Context, err error) {
	if errors.Is(err, domainknowledge.ErrNotFound) {
		writeKnowledgeError(c, http.StatusNotFound, types.CodeAgentNotFound, err)
		return
	}
	if errors.Is(err, domainknowledge.ErrConsentRequired) || errors.Is(err, domainknowledge.ErrUnsupportedDocument) || errors.Is(err, domainknowledge.ErrDocumentTooLarge) {
		writeKnowledgeError(c, http.StatusBadRequest, types.CodeIllegalParameter, err)
		return
	}
	writeKnowledgeError(c, http.StatusInternalServerError, types.CodeUnknownError, err)
}
func writeKnowledgeError(c *gin.Context, status int, code string, err error) {
	c.AbortWithStatusJSON(status, response.Failure(code, err.Error()))
}

func toKnowledgeBaseResponse(base domainknowledge.KnowledgeBase) dto.KnowledgeBaseResponse {
	return dto.KnowledgeBaseResponse{ID: base.ID, Name: base.Name, CreatedAt: base.CreatedAt, UpdatedAt: base.UpdatedAt}
}

func toKnowledgeBaseResponses(bases []domainknowledge.KnowledgeBase) []dto.KnowledgeBaseResponse {
	result := make([]dto.KnowledgeBaseResponse, 0, len(bases))
	for _, base := range bases {
		result = append(result, toKnowledgeBaseResponse(base))
	}
	return result
}

func toDocumentVersionResponse(version domainknowledge.DocumentVersion) dto.DocumentVersionResponse {
	return dto.DocumentVersionResponse{ID: version.ID, DocumentID: version.DocumentID, Version: version.Version, ContentType: version.ContentType, SizeBytes: version.SizeBytes, Status: string(version.Status), ErrorCode: version.ErrorCode, CreatedAt: version.CreatedAt}
}

func toDocumentVersionResponses(versions []domainknowledge.DocumentVersion) []dto.DocumentVersionResponse {
	result := make([]dto.DocumentVersionResponse, 0, len(versions))
	for _, version := range versions {
		result = append(result, toDocumentVersionResponse(version))
	}
	return result
}

func toKnowledgeSearchResponse(retrieval domainknowledge.RetrievalResult) dto.KnowledgeSearchResponse {
	evidence := make([]dto.KnowledgeEvidenceResponse, 0, len(retrieval.Evidence))
	for _, item := range retrieval.Evidence {
		evidence = append(evidence, dto.KnowledgeEvidenceResponse{Citation: item.Citation, Content: item.Content, Score: item.RerankScore})
	}
	return dto.KnowledgeSearchResponse{Evidence: evidence, NoEvidence: retrieval.NoEvidence}
}
