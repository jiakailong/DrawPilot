package knowledge

import (
	"bytes"
	"context"
	"io"
	"testing"

	domainknowledge "drawpilot/internal/domain/knowledge"
)

func TestIndexProcessorExtractsEmbedsAndCompletesJob(t *testing.T) {
	store := &memoryIndexStore{source: domainknowledge.IngestionSource{JobID: "j1", VersionID: "v1", DocumentID: "d1", UserID: "u1", KnowledgeBaseID: "kb1", DisplayName: "policy.md", ObjectKey: "o1", ContentType: "text/markdown"}}
	objects := &processorObjects{content: []byte("# 审批\n" + string(bytes.Repeat([]byte("流程内容。"), 80)))}
	vectors := &fakeVectorStore{}
	processor, err := NewIndexProcessor(store, objects, []Extractor{NewMarkdownExtractor()}, fakeEmbedder{}, vectors, DefaultChunkingConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := processor.Process(context.Background(), "j1"); err != nil || len(store.chunks) == 0 || len(vectors.upserted) != len(store.chunks) {
		t.Fatalf("Process() chunks=%d vectors=%d err=%v", len(store.chunks), len(vectors.upserted), err)
	}
}

type memoryIndexStore struct {
	source domainknowledge.IngestionSource
	chunks []domainknowledge.IndexedChunk
}

func (s *memoryIndexStore) LoadIngestionSource(context.Context, string) (domainknowledge.IngestionSource, error) {
	return s.source, nil
}
func (s *memoryIndexStore) CompleteIngestion(_ context.Context, _ string, chunks []domainknowledge.IndexedChunk) error {
	s.chunks = chunks
	return nil
}

type processorObjects struct{ content []byte }

func (s *processorObjects) Put(context.Context, string, io.Reader, int64, string) error { return nil }
func (s *processorObjects) Move(context.Context, string, string) error                  { return nil }
func (s *processorObjects) Delete(context.Context, string) error                        { return nil }
func (s *processorObjects) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.content)), nil
}
