package knowledge

import (
	"context"
	"fmt"
	"sort"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
)

const minRerankScore = 0.10

type HybridRetriever struct {
	embedder domainknowledge.Embedder
	lexical  domainknowledge.LexicalStore
	vectors  domainknowledge.VectorStore
	reranker domainknowledge.Reranker
}

func NewHybridRetriever(embedder domainknowledge.Embedder, lexical domainknowledge.LexicalStore, vectors domainknowledge.VectorStore, reranker domainknowledge.Reranker) (*HybridRetriever, error) {
	if embedder == nil || lexical == nil || vectors == nil || reranker == nil {
		return nil, fmt.Errorf("embedder, lexical store, vector store and reranker are required")
	}
	return &HybridRetriever{embedder: embedder, lexical: lexical, vectors: vectors, reranker: reranker}, nil
}

func (r *HybridRetriever) Retrieve(ctx context.Context, request domainknowledge.RetrievalRequest) (domainknowledge.RetrievalResult, error) {
	scope, err := domainknowledge.NewScope(request.Scope.UserID, request.Scope.KnowledgeBaseIDs)
	if err != nil {
		return domainknowledge.RetrievalResult{}, err
	}
	query := strings.TrimSpace(request.Query)
	if query == "" {
		return domainknowledge.RetrievalResult{NoEvidence: true}, nil
	}
	type lexicalResult struct {
		candidates []domainknowledge.Candidate
		err        error
	}
	lexicalCh := make(chan lexicalResult, 1)
	go func() {
		candidates, err := r.lexical.Search(ctx, scope, query, 40)
		lexicalCh <- lexicalResult{candidates, err}
	}()
	vectors, err := r.embedder.Embed(ctx, []string{query})
	if err != nil {
		return domainknowledge.RetrievalResult{}, err
	}
	if len(vectors) != 1 {
		return domainknowledge.RetrievalResult{}, fmt.Errorf("embedder returned %d query vectors", len(vectors))
	}
	dense, denseErr := r.vectors.Search(ctx, scope, vectors[0], 40)
	lexical := <-lexicalCh
	if denseErr != nil {
		return domainknowledge.RetrievalResult{}, denseErr
	}
	if lexical.err != nil {
		return domainknowledge.RetrievalResult{}, lexical.err
	}
	metrics := domainknowledge.RetrievalMetrics{DenseCandidates: len(dense), LexicalCandidates: len(lexical.candidates)}
	fused := domainknowledge.FuseRRF(dense, lexical.candidates, 60, 30)
	if len(fused) == 0 {
		return domainknowledge.RetrievalResult{NoEvidence: true, Metrics: metrics}, nil
	}
	metrics.RRFCandidates = len(fused)
	scores, err := r.reranker.Rerank(ctx, query, fused)
	if err != nil {
		return domainknowledge.RetrievalResult{}, err
	}
	if len(scores) != len(fused) {
		return domainknowledge.RetrievalResult{}, fmt.Errorf("reranker returned %d scores for %d candidates", len(scores), len(fused))
	}
	metrics.RerankedCandidates = len(fused)
	evidence := make([]domainknowledge.Evidence, 0, len(fused))
	for index, candidate := range fused {
		if scores[index] >= minRerankScore {
			evidence = append(evidence, domainknowledge.Evidence{Candidate: candidate, Citation: citationFor(candidate), RerankScore: scores[index]})
		}
	}
	sort.Slice(evidence, func(i, j int) bool {
		if evidence[i].RerankScore == evidence[j].RerankScore {
			return evidence[i].ChunkID < evidence[j].ChunkID
		}
		return evidence[i].RerankScore > evidence[j].RerankScore
	})
	limit := request.Limit
	if limit <= 0 || limit > 6 {
		limit = 6
	}
	if len(evidence) > limit {
		evidence = evidence[:limit]
	}
	return domainknowledge.RetrievalResult{Evidence: evidence, NoEvidence: len(evidence) == 0, Metrics: metrics}, nil
}

func citationFor(candidate domainknowledge.Candidate) string {
	parts := []string{strings.TrimSpace(candidate.Title)}
	if candidate.Page > 0 {
		parts = append(parts, fmt.Sprintf("第 %d 页", candidate.Page))
	}
	if heading := strings.TrimSpace(candidate.HeadingPath); heading != "" {
		parts = append(parts, heading)
	}
	return strings.Join(parts, " / ")
}
