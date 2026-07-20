package knowledge

import (
	"context"
	"errors"
	"testing"

	domainknowledge "drawpilot/internal/domain/knowledge"
	domaintool "drawpilot/internal/domain/tool"
)

func TestKnowledgeSearchToolBuildsScopeFromTrustedToolIdentity(t *testing.T) {
	retriever := &toolRecordingRetriever{result: domainknowledge.RetrievalResult{Evidence: []domainknowledge.Evidence{{
		Candidate: domainknowledge.Candidate{ChunkID: "chunk-a", Content: "审批由主管完成"}, Citation: "制度.md / 第 1 页", RerankScore: 0.9,
	}}}}
	gateway := domaintool.NewGateway([]domaintool.Definition{NewSearchTool(retriever)})

	result, err := gateway.Call(context.Background(), domaintool.Call{
		ToolID: "knowledge.search", UserID: "user-a", SessionID: "session-a",
		Arguments: map[string]any{"query": "审批规则", "knowledge_base_ids": []any{"kb-a"}},
	})
	if err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if got := retriever.request.Scope; got.UserID != "user-a" || len(got.KnowledgeBaseIDs) != 1 || got.KnowledgeBaseIDs[0] != "kb-a" {
		t.Fatalf("scope=%+v", got)
	}
	if result.Output["no_evidence"] != false {
		t.Fatalf("result=%+v", result)
	}
}

func TestKnowledgeSearchToolRejectsModelSuppliedUserID(t *testing.T) {
	gateway := domaintool.NewGateway([]domaintool.Definition{NewSearchTool(&toolRecordingRetriever{})})
	_, err := gateway.Call(context.Background(), domaintool.Call{
		ToolID: "knowledge.search", UserID: "user-a", SessionID: "session-a",
		Arguments: map[string]any{"query": "审批规则", "knowledge_base_ids": []any{"kb-a"}, "user_id": "user-b"},
	})
	if !errors.Is(err, domaintool.ErrInvalidCall) {
		t.Fatalf("Call() error=%v, want invalid call", err)
	}
}

type toolRecordingRetriever struct {
	request domainknowledge.RetrievalRequest
	result  domainknowledge.RetrievalResult
}

func (r *toolRecordingRetriever) Retrieve(_ context.Context, request domainknowledge.RetrievalRequest) (domainknowledge.RetrievalResult, error) {
	r.request = request
	return r.result, nil
}
