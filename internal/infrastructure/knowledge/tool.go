package knowledge

import (
	"context"
	"fmt"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
	domaintool "drawpilot/internal/domain/tool"
)

// NewSearchTool publishes private-knowledge retrieval through the governed
// tool gateway. The model can name a query and already-authorized knowledge
// bases, but it cannot supply a user ID: that identity must originate from an
// ADK invocation context and is carried in tool.Call by GatewayTool.
func NewSearchTool(retriever domainknowledge.Retriever) domaintool.Definition {
	return domaintool.Definition{
		ID:          "knowledge.search",
		Origin:      "local",
		Description: "Search the authenticated user's selected personal knowledge bases and return cited evidence",
		Disabled:    retriever == nil,
		Authorize: func(_ context.Context, call domaintool.Call) error {
			if strings.TrimSpace(call.UserID) == "" {
				return fmt.Errorf("authenticated user identity is required")
			}
			if strings.TrimSpace(call.SessionID) == "" {
				return fmt.Errorf("authenticated session identity is required")
			}
			return nil
		},
		Validate: validateKnowledgeSearch,
		Invoke: func(ctx context.Context, call domaintool.Call) (domaintool.Result, error) {
			query, knowledgeBaseIDs, err := parseKnowledgeSearchArguments(call.Arguments)
			if err != nil {
				return domaintool.Result{}, err
			}
			scope, err := domainknowledge.NewScope(call.UserID, knowledgeBaseIDs)
			if err != nil {
				return domaintool.Result{}, err
			}
			result, err := retriever.Retrieve(ctx, domainknowledge.RetrievalRequest{Scope: scope, Query: query, Limit: 6})
			if err != nil {
				return domaintool.Result{}, err
			}
			evidence := make([]map[string]any, 0, len(result.Evidence))
			for _, item := range result.Evidence {
				evidence = append(evidence, map[string]any{
					"citation": item.Citation,
					"content":  item.Content,
					"score":    item.RerankScore,
					"chunk_id": item.ChunkID,
				})
			}
			return domaintool.Result{Output: map[string]any{"evidence": evidence, "no_evidence": result.NoEvidence}}, nil
		},
	}
}

func validateKnowledgeSearch(call domaintool.Call) error {
	_, _, err := parseKnowledgeSearchArguments(call.Arguments)
	return err
}

func parseKnowledgeSearchArguments(arguments map[string]any) (string, []string, error) {
	for key := range arguments {
		if key != "query" && key != "knowledge_base_ids" {
			return "", nil, fmt.Errorf("argument %q is not allowed", key)
		}
	}
	query, ok := arguments["query"].(string)
	query = strings.TrimSpace(query)
	if !ok || query == "" {
		return "", nil, fmt.Errorf("argument %q must be a non-empty string", "query")
	}
	values, ok := arguments["knowledge_base_ids"]
	if !ok {
		return "", nil, fmt.Errorf("argument %q is required", "knowledge_base_ids")
	}
	ids, err := stringSlice(values)
	if err != nil || len(ids) == 0 {
		if err == nil {
			err = fmt.Errorf("knowledge_base_ids cannot be empty")
		}
		return "", nil, err
	}
	return query, ids, nil
}

func stringSlice(value any) ([]string, error) {
	var raw []any
	switch typed := value.(type) {
	case []any:
		raw = typed
	case []string:
		raw = make([]any, len(typed))
		for index, item := range typed {
			raw[index] = item
		}
	default:
		return nil, fmt.Errorf("knowledge_base_ids must be an array of strings")
	}
	ids := make([]string, 0, len(raw))
	for _, item := range raw {
		id, ok := item.(string)
		id = strings.TrimSpace(id)
		if !ok || id == "" {
			return nil, fmt.Errorf("knowledge_base_ids must contain non-empty strings")
		}
		ids = append(ids, id)
	}
	return ids, nil
}
