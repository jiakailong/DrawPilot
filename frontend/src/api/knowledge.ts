import { API_CONFIG } from '@/config/api-config';
import { authenticatedFetch } from '@/api/auth';
import responseParser from '@/api/http-response';
import type { DocumentVersionDTO, KnowledgeBaseDTO, KnowledgeSearchResultDTO, Response } from '@/types/api';

const { parseAPIResponse } = responseParser;

async function readResponse<T>(response: globalThis.Response): Promise<Response<T>> {
  return await parseAPIResponse(response) as Response<T>;
}

export const knowledgeApi = {
  async listKnowledgeBases(): Promise<KnowledgeBaseDTO[]> {
    const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/knowledge-bases`);
    return (await readResponse<KnowledgeBaseDTO[]>(response)).data || [];
  },
  async createKnowledgeBase(name: string): Promise<KnowledgeBaseDTO> {
    const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/knowledge-bases`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name }),
    });
    return (await readResponse<KnowledgeBaseDTO>(response)).data;
  },
  async listDocuments(knowledgeBaseID: string): Promise<DocumentVersionDTO[]> {
    const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/knowledge-bases/${encodeURIComponent(knowledgeBaseID)}/documents`);
    return (await readResponse<DocumentVersionDTO[]>(response)).data || [];
  },
  async uploadDocument(knowledgeBaseID: string, file: File, consent: boolean): Promise<DocumentVersionDTO> {
    const form = new FormData();
    form.set('file', file);
    form.set('consent', String(consent));
    const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/knowledge-bases/${encodeURIComponent(knowledgeBaseID)}/documents`, {
      method: 'POST', body: form,
    });
    return (await readResponse<DocumentVersionDTO>(response)).data;
  },
  async deleteDocument(knowledgeBaseID: string, documentID: string): Promise<void> {
    const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/knowledge-bases/${encodeURIComponent(knowledgeBaseID)}/documents/${encodeURIComponent(documentID)}`, { method: 'DELETE' });
    if (!response.ok && response.status !== 204) {
      const raw = await response.text();
      throw new Error(raw || `HTTP ${response.status}`);
    }
  },
  async search(knowledgeBaseID: string, query: string): Promise<KnowledgeSearchResultDTO> {
    const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/knowledge-bases/${encodeURIComponent(knowledgeBaseID)}/search`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ query }),
    });
    return (await readResponse<KnowledgeSearchResultDTO>(response)).data;
  },
};
