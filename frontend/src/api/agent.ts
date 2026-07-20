import { API_CONFIG } from '@/config/api-config';
import { decodeChatStreamMessage, parseChatStreamSseField } from '@/api/sse';
import { authenticatedFetch } from '@/api/auth';
import {
    Response, 
    AiAgentConfigResponseDTO, 
    CreateSessionResponseDTO, 
    ChatRequestDTO, 
    ChatResponseDTO,
    KnowledgeEvidenceDTO
} from '@/types/api';

export interface ChatStreamOptions {
    signal?: AbortSignal;
    onDelta?: (delta: string, accumulated: string) => void;
    onSources?: (sources: { evidence: KnowledgeEvidenceDTO[]; noEvidence: boolean }) => void;
}

type JsonRecord = Record<string, unknown>;

const asJsonRecord = (value: unknown): JsonRecord | null => {
    return typeof value === 'object' && value !== null ? value as JsonRecord : null;
};

const parseJsonRecord = (raw: string): JsonRecord | null => {
    try {
        return asJsonRecord(JSON.parse(raw));
    } catch {
        return null;
    }
};

const responseErrorMessage = (raw: string, fallback: string): string => {
    const parsed = parseJsonRecord(raw);
    if (parsed) {
        for (const key of ['info', 'message', 'error']) {
            const value = parsed[key];
            if (typeof value === 'string' && value.trim()) {
                return value;
            }
        }
    }
    return raw.trim() || fallback;
};

const handleResponse = async <T>(response: globalThis.Response): Promise<Response<T>> => {
    if (!response.ok) {
        const errorText = await response.text();
        throw new Error(`HTTP error! status: ${response.status}, message: ${errorText}`);
    }
    const data = await response.json();
    if (data.code !== "0000") {
        throw new Error(data.info || 'Unknown API error');
    }
    return data;
};

export const agentApi = {
    /**
     * Query AI Agent Config List
     * Path: /api/v1/query_ai_agent_config_list
     */
    queryAiAgentConfigList: async (): Promise<Response<AiAgentConfigResponseDTO[]>> => {
        const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/query_ai_agent_config_list`, {
            method: 'GET',
            headers: {
                'Content-Type': 'application/json',
            },
        });
        return handleResponse<AiAgentConfigResponseDTO[]>(response);
    },

    /**
     * Create Session
     * Path: /api/v1/create_session
     */
    createSession: async (
        agentId: string,
        options: { signal?: AbortSignal } = {}
    ): Promise<Response<CreateSessionResponseDTO>> => {
        const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/create_session`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
            },
            body: JSON.stringify({ agentId }),
            signal: options.signal,
        });
        return handleResponse<CreateSessionResponseDTO>(response);
    },

    /**
     * Chat
     * Path: /api/v1/chat
     */
    chat: async (data: ChatRequestDTO): Promise<Response<ChatResponseDTO>> => {
        const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/chat`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
            },
            body: JSON.stringify(data),
        });
        return handleResponse<ChatResponseDTO>(response);
    },

    /**
     * Stream chat deltas over a POST Server-Sent Events response.
     * The returned content is complete: either an explicit `done` event or EOF
     * terminates the stream. Callers must not treat individual deltas as valid
     * Draw.io XML.
     */
    chatStream: async (
        data: ChatRequestDTO,
        options: ChatStreamOptions = {}
    ): Promise<string> => {
        const response = await authenticatedFetch(`${API_CONFIG.BASE_URL}/chat_stream`, {
            method: 'POST',
            headers: {
                'Accept': 'text/event-stream',
                'Content-Type': 'application/json',
            },
            body: JSON.stringify(data),
            signal: options.signal,
        });

        const contentType = (response.headers.get('content-type') || '').toLowerCase();
        if (!response.ok || !contentType.includes('text/event-stream')) {
            const raw = await response.text();
            const message = responseErrorMessage(
                raw,
                response.ok
                    ? `Expected text/event-stream, received ${contentType || 'an unknown content type'}`
                    : `HTTP error! status: ${response.status}`
            );

            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}, message: ${message}`);
            }

            const parsed = contentType.includes('application/json') ? parseJsonRecord(raw) : null;
            if (parsed && parsed.code !== undefined && parsed.code !== '0000') {
                throw new Error(message);
            }
            throw new Error(`Unexpected response from chat stream: ${message}`);
        }

        if (!response.body) {
            throw new Error('Chat stream response body is unavailable');
        }

        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let streamBuffer = '';
        let eventName = '';
        let dataLines: string[] = [];
        let accumulated = '';
        let completed = false;

        const dispatchEvent = () => {
            if (!eventName && dataLines.length === 0) {
                return;
            }

            const name = eventName || 'message';
            const eventData = dataLines.join('\n');
            eventName = '';
            dataLines = [];

            if (name === 'ready' || name === 'ping') {
                return;
            }
            if (name === 'done') {
                completed = true;
                return;
            }
            if (name === 'error') {
                throw new Error(eventData || 'Chat stream failed');
            }
            if (name !== 'message') {
                if (name === 'sources') {
                    const sourcePayload = parseJsonRecord(eventData);
                    const rawEvidence = sourcePayload?.evidence;
                    const evidence = Array.isArray(rawEvidence)
                        ? rawEvidence.filter((item): item is KnowledgeEvidenceDTO => {
                            const value = asJsonRecord(item);
                            return value !== null && typeof value.citation === 'string' && typeof value.content === 'string' && typeof value.score === 'number';
                        })
                        : [];
                    options.onSources?.({ evidence, noEvidence: sourcePayload?.noEvidence === true });
                }
                return;
            }

            const delta = decodeChatStreamMessage(eventData);
            accumulated += delta;
            options.onDelta?.(delta, accumulated);
        };

        const processLine = (line: string) => {
            if (line === '') {
                dispatchEvent();
                return;
            }
            if (line.startsWith(':')) {
                return;
            }

            const { field, value } = parseChatStreamSseField(line);

            if (field === 'event') {
                eventName = value;
            } else if (field === 'data') {
                // Gin writes `data:` directly before the payload. Do not strip
                // a leading space here: for legacy raw deltas it is content,
                // not optional SSE formatting whitespace.
                dataLines.push(value);
            }
        };

        const drainLines = (flush = false) => {
            let start = 0;
            let index = 0;

            while (index < streamBuffer.length) {
                const char = streamBuffer[index];
                if (char !== '\n' && char !== '\r') {
                    index += 1;
                    continue;
                }
                if (char === '\r' && index + 1 === streamBuffer.length && !flush) {
                    break;
                }

                processLine(streamBuffer.slice(start, index));
                index += char === '\r' && streamBuffer[index + 1] === '\n' ? 2 : 1;
                start = index;
            }

            streamBuffer = streamBuffer.slice(start);
            if (flush) {
                if (streamBuffer) {
                    processLine(streamBuffer);
                    streamBuffer = '';
                }
                dispatchEvent();
            }
        };

        try {
            while (!completed) {
                const { value, done } = await reader.read();
                if (done) {
                    streamBuffer += decoder.decode();
                    drainLines(true);
                    break;
                }
                streamBuffer += decoder.decode(value, { stream: true });
                drainLines();
            }

            if (completed) {
                await reader.cancel();
            }
            return accumulated;
        } catch (error) {
            try {
                await reader.cancel(error);
            } catch {
                // Preserve the original stream/parsing error.
            }
            throw error;
        } finally {
            reader.releaseLock();
        }
    }
};
