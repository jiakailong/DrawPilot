export interface Response<T> {
    code: string;
    info: string;
    data: T;
}

export interface AiAgentConfigResponseDTO {
    agentId: string;
    agentName: string;
    agentDesc: string;
}

export interface CreateSessionRequestDTO {
    agentId: string;
}

export interface CreateSessionResponseDTO {
    sessionId: string;
}

export interface ChatRequestDTO {
    agentId: string;
    sessionId: string;
    message: string;
    knowledgeBaseIds?: string[];
}

export interface KnowledgeEvidenceDTO {
    citation: string;
    content: string;
    score: number;
}

export interface ChatResponseDTO {
    content: string;
    evidence: KnowledgeEvidenceDTO[];
    noEvidence: boolean;
}

export interface KnowledgeBaseDTO {
    id: string;
    name: string;
    createdAt: string;
    updatedAt: string;
}

export interface DocumentVersionDTO {
    id: string;
    documentId: string;
    version: number;
    contentType: string;
    sizeBytes: number;
    status: 'pending' | 'indexing' | 'ready' | 'failed' | 'deleted';
    errorCode: string;
    createdAt: string;
}

export interface KnowledgeSearchResultDTO {
    evidence: KnowledgeEvidenceDTO[];
    noEvidence: boolean;
}
