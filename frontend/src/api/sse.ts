/**
 * Decode the DrawPilot chat SSE message envelope.
 *
 * New servers send {"content":"..."} so whitespace and newlines survive SSE
 * framing exactly. Returning the original event data keeps compatibility with
 * older servers that sent raw deltas.
 */
export const decodeChatStreamMessage = (eventData: string): string => {
    try {
        const parsed: unknown = JSON.parse(eventData);
        if (typeof parsed === 'object' && parsed !== null && 'content' in parsed) {
            const content = (parsed as { content?: unknown }).content;
            if (typeof content === 'string') {
                return content;
            }
        }
    } catch {
        // Fall through to the legacy raw-data representation.
    }
    return eventData;
};

export interface ChatStreamSseField {
    field: string;
    value: string;
}

/**
 * Parse one SSE field using DrawPilot's compatibility rules.
 *
 * Gin emits `data:` immediately followed by the payload, so a leading space
 * after that colon belongs to legacy raw message content. Other fields still
 * follow the SSE convention of ignoring one optional formatting space.
 */
export const parseChatStreamSseField = (line: string): ChatStreamSseField => {
    const separator = line.indexOf(':');
    const field = separator >= 0 ? line.slice(0, separator) : line;
    const rawValue = separator >= 0 ? line.slice(separator + 1) : '';

    return {
        field,
        value: field === 'data'
            ? rawValue
            : rawValue.startsWith(' ') ? rawValue.slice(1) : rawValue,
    };
};
