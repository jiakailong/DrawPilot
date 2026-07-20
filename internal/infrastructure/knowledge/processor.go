package knowledge

import (
	"context"
	"fmt"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
	"github.com/google/uuid"
)

type IndexStore interface {
	LoadIngestionSource(context.Context, string) (domainknowledge.IngestionSource, error)
	CompleteIngestion(context.Context, string, []domainknowledge.IndexedChunk) error
}

type IndexProcessor struct {
	store      IndexStore
	objects    ObjectStore
	extractors []Extractor
	embedder   domainknowledge.Embedder
	vectors    domainknowledge.VectorStore
	chunking   ChunkingConfig
}

func NewIndexProcessor(store IndexStore, objects ObjectStore, extractors []Extractor, embedder domainknowledge.Embedder, vectors domainknowledge.VectorStore, chunking ChunkingConfig) (*IndexProcessor, error) {
	if store == nil || objects == nil || len(extractors) == 0 || embedder == nil || vectors == nil {
		return nil, fmt.Errorf("index store, object store, extractors, embedder and vector store are required")
	}
	return &IndexProcessor{store: store, objects: objects, extractors: append([]Extractor(nil), extractors...), embedder: embedder, vectors: vectors, chunking: chunking}, nil
}

func (p *IndexProcessor) Process(ctx context.Context, jobID string) error {
	source, err := p.store.LoadIngestionSource(ctx, jobID)
	if err != nil {
		return err
	}
	extractor := p.extractorFor(source.ContentType)
	if extractor == nil {
		return domainknowledge.ErrUnsupportedDocument
	}
	object, err := p.objects.Get(ctx, source.ObjectKey)
	if err != nil {
		return err
	}
	defer object.Close()
	document, err := extractor.Extract(ctx, object)
	if err != nil {
		return err
	}
	document.Title = source.DisplayName
	chunks, err := ChunkDocument(document, p.chunking)
	if err != nil {
		return err
	}
	if len(chunks) == 0 {
		return domainknowledge.ErrDocumentTextUnavailable
	}
	inputs := make([]string, len(chunks))
	for i := range chunks {
		inputs[i] = chunks[i].Content
	}
	vectors, err := p.embedder.Embed(ctx, inputs)
	if err != nil {
		return err
	}
	if len(vectors) != len(chunks) {
		return fmt.Errorf("embedder returned %d vectors for %d chunks", len(vectors), len(chunks))
	}
	if err := p.vectors.EnsureCollection(ctx); err != nil {
		return err
	}
	points := make([]domainknowledge.VectorPoint, len(chunks))
	indexed := make([]domainknowledge.IndexedChunk, len(chunks))
	for i, chunk := range chunks {
		vectorID := uuid.NewString()
		points[i] = domainknowledge.VectorPoint{ID: vectorID, VersionID: source.VersionID, UserID: source.UserID, KnowledgeBaseID: source.KnowledgeBaseID, DocumentID: source.DocumentID, ChunkID: chunk.ID, Title: chunk.Title, Content: chunk.Content, Page: chunk.Page, HeadingPath: chunk.HeadingPath, Vector: vectors[i]}
		indexed[i] = domainknowledge.IndexedChunk{ID: chunk.ID, VersionID: source.VersionID, DocumentID: source.DocumentID, UserID: source.UserID, KnowledgeBaseID: source.KnowledgeBaseID, Title: chunk.Title, Content: chunk.Content, ParentContent: chunk.ParentContent, Page: chunk.Page, HeadingPath: chunk.HeadingPath, Ordinal: chunk.Ordinal, VectorID: vectorID}
	}
	if err := p.vectors.Upsert(ctx, points); err != nil {
		return err
	}
	if err := p.store.CompleteIngestion(ctx, jobID, indexed); err != nil {
		scope, scopeErr := domainknowledge.NewScope(source.UserID, []string{source.KnowledgeBaseID})
		if scopeErr == nil {
			_ = p.vectors.DeleteDocument(ctx, scope, source.DocumentID)
		}
		return err
	}
	return nil
}

func (p *IndexProcessor) extractorFor(contentType string) Extractor {
	for _, extractor := range p.extractors {
		if extractor.Supports(strings.TrimSpace(contentType)) {
			return extractor
		}
	}
	return nil
}
