import type { NativeHistoryActivity, NativeHistoryMessage } from './provider-adapter.ts';

/** Converts provider timestamps to stable ISO values while tolerating missing historical metadata. */
export function historyTimestamp(value: unknown, fallback = new Date(0).toISOString()): string {
  const date = value instanceof Date
    ? value
    : typeof value === 'number'
      ? new Date(value < 1_000_000_000_000 ? value * 1_000 : value)
      : typeof value === 'string'
        ? new Date(value)
        : undefined;
  return date && Number.isFinite(date.getTime()) ? date.toISOString() : fallback;
}

/** Extracts readable text from common Provider content blocks without leaking binary payloads. */
export function historyText(value: unknown): string {
  if (typeof value === 'string') return value;
  if (Array.isArray(value)) return value.map(historyText).filter(Boolean).join('\n');
  if (!value || typeof value !== 'object') return '';
  const record = value as Record<string, unknown>;
  for (const key of ['text', 'thinking', 'content', 'output', 'result', 'summary', 'message']) {
    const text = historyText(record[key]);
    if (text) return text;
  }
  return '';
}

/** Preserves structured tool details when a Provider does not expose a direct text field. */
export function historyDetail(value: unknown): string {
  const text = historyText(value);
  if (text) return text;
  try { return value === undefined ? '' : JSON.stringify(value, null, 2); }
  catch { return String(value ?? ''); }
}

/** Normalizes block-based user and assistant messages plus their tool and metadata activities. */
export function normalizeHistoryMessage(
  key: string,
  role: unknown,
  content: unknown,
  createdAt: string,
  sourceOrdinal = 0,
): { messages: NativeHistoryMessage[]; activities: NativeHistoryActivity[]; nextSourceOrdinal: number } {
  const envelope = content && typeof content === 'object' && !Array.isArray(content) ? content as Record<string, unknown> : undefined;
  const effectiveRole = role ?? envelope?.role;
  const normalizedRole = effectiveRole === 'assistant' ? 'assistant' : effectiveRole === 'user' ? 'user' : undefined;
  const messageContent = envelope && 'role' in envelope && 'content' in envelope ? envelope.content : content;
  const blocks = Array.isArray(messageContent) ? messageContent : [messageContent];
  const messages: NativeHistoryMessage[] = [];
  const activities: NativeHistoryActivity[] = [];
  const images: NonNullable<NativeHistoryMessage['images']> = [];
  let textIndex = 0;
  let nextSourceOrdinal = sourceOrdinal;

  if (effectiveRole === 'toolResult') {
    const failed = envelope?.isError === true || envelope?.is_error === true;
    const toolCallId = typeof envelope?.toolCallId === 'string' ? envelope.toolCallId : typeof envelope?.tool_use_id === 'string' ? envelope.tool_use_id : key;
    activities.push({
      key,
      sourceOrdinal: nextSourceOrdinal++,
      kind: 'tool',
      title: typeof envelope?.toolName === 'string' ? envelope.toolName : 'Tool activity',
      detail: historyText(envelope?.content) || undefined,
      status: failed ? 'failed' : 'done',
      toolCallId,
      createdAt,
      payload: { type: 'toolResult' },
    });
    return { messages, activities, nextSourceOrdinal };
  }

  for (const block of blocks) {
    const record = block && typeof block === 'object' ? block as Record<string, unknown> : undefined;
    const type = typeof record?.type === 'string' ? record.type : '';
    const blockKey = typeof record?.id === 'string' ? record.id : `${key}:${textIndex++}`;
    if (type === 'image' || type === 'input_image' || type === 'inputImage' || type === 'file' && typeof record?.mime === 'string' && record.mime.startsWith('image/')) {
      const source = record?.source && typeof record.source === 'object' ? record.source as Record<string, unknown> : undefined;
      const url = typeof record?.url === 'string' ? record.url : typeof record?.imageUrl === 'string' ? record.imageUrl : undefined;
      const data = typeof record?.data === 'string' ? record.data : typeof source?.data === 'string' ? source.data : url?.match(/^data:image\/[a-z0-9.+-]+;base64,(.+)$/i)?.[1];
      if (data) images.push({ name: typeof record?.filename === 'string' ? record.filename : 'Imported image', data });
      continue;
    }
    if (type === 'thinking' || type === 'reasoning') {
      const text = historyText(record);
      if (text) messages.push({ key: blockKey, sourceOrdinal: nextSourceOrdinal++, role: 'assistant', stream: 'reasoning', content: text, createdAt });
      continue;
    }
    if (type === 'tool_use' || type === 'tool' || type === 'tool_result' || type === 'toolCall') {
      const state = record?.state && typeof record.state === 'object' ? record.state as Record<string, unknown> : undefined;
      const failed = state?.status === 'error' || record?.is_error === true || record?.isError === true;
      const title = typeof record!.name === 'string' ? record!.name : typeof record!.toolName === 'string' ? record!.toolName : typeof record!.tool === 'string' ? record!.tool : 'Tool activity';
      activities.push({
        key: blockKey,
        sourceOrdinal: nextSourceOrdinal++,
        kind: 'tool',
        title,
        detail: historyDetail(state?.output ?? state?.error ?? record!.content ?? record!.input ?? record!.arguments) || undefined,
        status: failed ? 'failed' : 'done',
        toolCallId: typeof record!.toolCallId === 'string' ? record!.toolCallId : typeof record!.tool_use_id === 'string' ? record!.tool_use_id : typeof record!.callID === 'string' ? record!.callID : blockKey,
        createdAt,
        payload: { type },
      });
      continue;
    }
    if (type === 'patch') {
      activities.push({ key: blockKey, sourceOrdinal: nextSourceOrdinal++, kind: 'diff', title: 'Files changed', detail: historyText(record?.files) || undefined, status: 'done', createdAt, payload: { type } });
      continue;
    }
    if (type === 'retry') {
      activities.push({ key: blockKey, sourceOrdinal: nextSourceOrdinal++, kind: 'warning', title: 'Request retried', detail: historyText(record) || undefined, status: 'resolved', createdAt, payload: { type } });
      continue;
    }
    if (type === 'compaction' || type === 'compact' || type === 'system' || type === 'branch_summary') {
      activities.push({ key: blockKey, sourceOrdinal: nextSourceOrdinal++, kind: 'status', title: type === 'branch_summary' ? 'Branch summary' : 'Conversation context updated', detail: historyText(record) || undefined, status: 'resolved', createdAt, payload: { type } });
      continue;
    }
    const text = historyText(block);
    if (normalizedRole && text) messages.push({ key: blockKey, sourceOrdinal: nextSourceOrdinal++, role: normalizedRole, content: text, createdAt });
  }
  if (images.length > 0 && normalizedRole && !messages.some((message) => message.role === normalizedRole)) messages.push({ key: `${key}:images`, sourceOrdinal: nextSourceOrdinal++, role: normalizedRole, content: '', createdAt });
  if (images.length > 0) {
    const target = [...messages].reverse().find((message) => message.role === normalizedRole);
    if (target) target.images = images.slice(0, 8);
  }
  return { messages, activities, nextSourceOrdinal };
}
