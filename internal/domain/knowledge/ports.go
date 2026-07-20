package knowledge

import "context"

type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
}

type Reranker interface {
	Rerank(context.Context, string, []Candidate) ([]float64, error)
}

type VectorStore interface {
	EnsureCollection(context.Context) error
	Upsert(context.Context, []VectorPoint) error
	Search(context.Context, Scope, []float32, int) ([]Candidate, error)
	DeleteDocument(context.Context, Scope, string) error
}

type LexicalStore interface {
	Search(context.Context, Scope, string, int) ([]Candidate, error)
}

type Retriever interface {
	Retrieve(context.Context, RetrievalRequest) (RetrievalResult, error)
}
