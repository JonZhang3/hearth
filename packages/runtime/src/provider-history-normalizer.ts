import { basename, isAbsolute } from 'node:path';
import { parseUserAttachmentEnvelope } from '@hearth/core';
import {
  ProviderToolActivityPayloadSchema,
  type ProviderToolActivityPayload,
} from '@hearth/contracts';
import type { NativeHistoryActivity, NativeHistoryMessage } from './provider-adapter.ts';
import { toolItemType, toolPresentation } from './providers/shared.ts';
import { isChatSystemMessage } from './chat-system-message.ts';

/** Converts provider timestamps to stable ISO values while tolerating missing historical metadata. */
export function historyTimestamp(value: unknown, fallback = new Date(0).toISOString()): string {
  const date =
    value instanceof Date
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
  try {
    return value === undefined ? '' : JSON.stringify(value, null, 2);
  } catch {
    return String(value ?? '');
  }
}

/** Builds the same structured tool payload used by live Provider events. */
export function historyToolActivity(
  key: string,
  type: string,
  value: Record<string, unknown>,
  createdAt: string,
  sourceOrdinal: number,
): NativeHistoryActivity {
  const state =
    value.state && typeof value.state === 'object'
      ? (value.state as Record<string, unknown>)
      : undefined;
  const toolName =
    typeof value.name === 'string'
      ? value.name
      : typeof value.toolName === 'string'
        ? value.toolName
        : typeof value.tool === 'string'
          ? value.tool
          : typeof value.command === 'string'
            ? 'shell'
            : type || 'Tool';
  const input =
    state?.input ??
    value.input ??
    value.arguments ??
    value.args ??
    (typeof value.command === 'string' ? { command: value.command } : undefined);
  const output = state?.output ?? state?.error ?? value.output ?? value.result ?? value.content;
  const statusValue = state?.status ?? value.status;
  const failed =
    statusValue === 'error' ||
    statusValue === 'failed' ||
    value.is_error === true ||
    value.isError === true;
  const detail = historyDetail(output ?? input) || undefined;
  const presentation = toolPresentation(toolName, input);
  const changedFiles = readChangedFiles(value.files ?? state?.files ?? value.changedFiles);
  const payload: ProviderToolActivityPayload = ProviderToolActivityPayloadSchema.parse({
    toolName,
    toolCallId:
      typeof value.toolCallId === 'string'
        ? value.toolCallId
        : typeof value.tool_use_id === 'string'
          ? value.tool_use_id
          : typeof value.callID === 'string'
            ? value.callID
            : key,
    itemType: type === 'fileChange' || type === 'patch' ? 'file-change' : toolItemType(toolName),
    action: type === 'fileChange' || type === 'patch' ? 'edit' : presentation.action,
    title:
      typeof value.title === 'string'
        ? value.title
        : typeof value.command === 'string'
          ? value.command
          : toolName,
    ...(presentation.target ? { target: presentation.target } : {}),
    ...(detail ? { detail, outputDelta: detail } : {}),
    ...(input !== undefined ? { input } : {}),
    ...(output !== undefined ? { result: { structured: output } } : {}),
    ...(typeof value.exitCode === 'number' ? { exitCode: value.exitCode } : {}),
    ...(changedFiles.length > 0 ? { changedFiles } : {}),
    status: failed ? 'failed' : 'completed',
    data: { type },
  });
  return {
    key,
    providerRefs: { itemId: key },
    sourceOrdinal,
    kind:
      payload.itemType === 'file-change' ? 'diff' : payload.itemType === 'plan' ? 'plan' : 'tool',
    title: payload.title ?? toolName,
    detail,
    status: failed ? 'failed' : 'done',
    toolCallId: payload.toolCallId,
    createdAt,
    payload,
  };
}

/** Extracts stable file paths from common Provider change payloads. */
function readChangedFiles(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return [
    ...new Set(
      value.flatMap((entry) => {
        if (typeof entry === 'string') return entry.trim() ? [entry.trim()] : [];
        if (!entry || typeof entry !== 'object') return [];
        const record = entry as Record<string, unknown>;
        const path = record.path ?? record.filePath ?? record.file_path;
        return typeof path === 'string' && path.trim() ? [path.trim()] : [];
      }),
    ),
  ];
}

/** Normalizes block-based user and assistant messages plus their tool and metadata activities. */
export function normalizeHistoryMessage(
  key: string,
  role: unknown,
  content: unknown,
  createdAt: string,
  sourceOrdinal = 0,
): {
  messages: NativeHistoryMessage[];
  activities: NativeHistoryActivity[];
  nextSourceOrdinal: number;
} {
  const envelope =
    content && typeof content === 'object' && !Array.isArray(content)
      ? (content as Record<string, unknown>)
      : undefined;
  const effectiveRole = role ?? envelope?.role;
  const normalizedRole =
    effectiveRole === 'assistant' ? 'assistant' : effectiveRole === 'user' ? 'user' : undefined;
  const messageContent =
    envelope && 'role' in envelope && 'content' in envelope ? envelope.content : content;
  const blocks = Array.isArray(messageContent) ? messageContent : [messageContent];
  const messages: NativeHistoryMessage[] = [];
  const activities: NativeHistoryActivity[] = [];
  const images: NonNullable<NativeHistoryMessage['images']> = [];
  const localImages: NonNullable<NativeHistoryMessage['localImages']> = [];
  let textIndex = 0;
  let nextSourceOrdinal = sourceOrdinal;

  if (effectiveRole === 'toolResult') {
    activities.push(
      historyToolActivity(key, 'toolResult', envelope ?? {}, createdAt, nextSourceOrdinal++),
    );
    return { messages, activities, nextSourceOrdinal };
  }

  for (const block of blocks) {
    const record =
      block && typeof block === 'object' ? (block as Record<string, unknown>) : undefined;
    const type = typeof record?.type === 'string' ? record.type : '';
    const blockKey = typeof record?.id === 'string' ? record.id : `${key}:${textIndex++}`;
    if (type === 'localImage') {
      if (normalizedRole === 'user' && typeof record?.path === 'string' && isAbsolute(record.path))
        localImages.push({ name: basename(record.path), path: record.path });
      continue;
    }
    if (
      type === 'image' ||
      type === 'input_image' ||
      type === 'inputImage' ||
      (type === 'file' && typeof record?.mime === 'string' && record.mime.startsWith('image/'))
    ) {
      const source =
        record?.source && typeof record.source === 'object'
          ? (record.source as Record<string, unknown>)
          : undefined;
      const url =
        typeof record?.url === 'string'
          ? record.url
          : typeof record?.imageUrl === 'string'
            ? record.imageUrl
            : undefined;
      const data =
        typeof record?.data === 'string'
          ? record.data
          : typeof source?.data === 'string'
            ? source.data
            : url?.match(/^data:image\/[a-z0-9.+-]+;base64,(.+)$/i)?.[1];
      if (data)
        images.push({
          name: typeof record?.filename === 'string' ? record.filename : 'Imported image',
          data,
        });
      continue;
    }
    if (type === 'thinking' || type === 'reasoning') {
      const text = historyText(record);
      if (text)
        messages.push({
          key: blockKey,
          sourceOrdinal: nextSourceOrdinal++,
          role: 'assistant',
          stream: 'reasoning',
          content: text,
          createdAt,
        });
      continue;
    }
    if (type === 'tool_use' || type === 'tool' || type === 'tool_result' || type === 'toolCall') {
      activities.push(historyToolActivity(blockKey, type, record!, createdAt, nextSourceOrdinal++));
      continue;
    }
    if (type === 'patch') {
      activities.push(historyToolActivity(blockKey, type, record!, createdAt, nextSourceOrdinal++));
      continue;
    }
    if (type === 'retry') {
      activities.push({
        key: blockKey,
        sourceOrdinal: nextSourceOrdinal++,
        kind: 'warning',
        title: 'Request retried',
        detail: historyText(record) || undefined,
        status: 'resolved',
        createdAt,
        payload: { type },
      });
      continue;
    }
    if (
      type === 'compaction' ||
      type === 'compact' ||
      type === 'system' ||
      type === 'branch_summary'
    ) {
      activities.push({
        key: blockKey,
        sourceOrdinal: nextSourceOrdinal++,
        kind: 'status',
        title: type === 'branch_summary' ? 'Branch summary' : 'Conversation context updated',
        detail: historyText(record) || undefined,
        status: 'resolved',
        createdAt,
        payload: { type },
      });
      continue;
    }
    const text = historyText(block);
    if (normalizedRole === 'user') {
      for (const file of parseUserAttachmentEnvelope(text).mentionedFiles) {
        if (file.image && isAbsolute(file.path) && basename(file.path) === file.name)
          localImages.push({ name: file.name, path: file.path });
      }
    }
    if (normalizedRole && text)
      messages.push({
        key: blockKey,
        sourceOrdinal: nextSourceOrdinal++,
        role: normalizedRole,
        ...(normalizedRole === 'user' && isChatSystemMessage(text)
          ? { source: 'agent-notification' as const }
          : {}),
        content: text,
        createdAt,
      });
  }
  if (
    (images.length > 0 || localImages.length > 0) &&
    normalizedRole &&
    !messages.some((message) => message.role === normalizedRole)
  )
    messages.push({
      key: `${key}:images`,
      sourceOrdinal: nextSourceOrdinal++,
      role: normalizedRole,
      content: '',
      createdAt,
    });
  if (images.length > 0) {
    const target = [...messages].reverse().find((message) => message.role === normalizedRole);
    if (target) target.images = images.slice(0, 8);
  }
  if (localImages.length > 0) {
    const target = [...messages].reverse().find((message) => message.role === 'user');
    if (target)
      target.localImages = [
        ...new Map(localImages.map((image) => [image.path, image])).values(),
      ].slice(0, 8);
  }
  return { messages, activities, nextSourceOrdinal };
}
