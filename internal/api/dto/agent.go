package dto

type AiAgentConfigResponse struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	AgentDesc string `json:"agentDesc"`
}

type CreateSessionRequest struct {
	AgentID string `json:"agentId"`
}

type CreateSessionResponse struct {
	SessionID string `json:"sessionId"`
}

type ChatRequest struct {
	AgentID          string   `json:"agentId"`
	SessionID        string   `json:"sessionId"`
	Message          string   `json:"message"`
	KnowledgeBaseIDs []string `json:"knowledgeBaseIds"`
}

type ChatResponse struct {
	Content    string                      `json:"content"`
	Evidence   []KnowledgeEvidenceResponse `json:"evidence"`
	NoEvidence bool                        `json:"noEvidence"`
}

type ChatSources struct {
	Evidence   []KnowledgeEvidenceResponse `json:"evidence"`
	NoEvidence bool                        `json:"noEvidence"`
}
