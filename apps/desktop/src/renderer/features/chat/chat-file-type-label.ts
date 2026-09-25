import type { ChatFile } from '@hearth/contracts';

const MIME_TYPE_LABELS: Readonly<Record<string, string>> = {
  'application/json': 'JSON',
  'application/pdf': 'PDF',
  'application/xml': 'XML',
  'application/zip': 'ZIP',
  'text/csv': 'CSV',
  'text/html': 'HTML',
  'text/markdown': 'MD',
  'text/plain': 'TXT',
};

/** Returns a compact, stable file-type label without exposing raw MIME details in the UI. */
export function chatFileTypeLabel(file: Pick<ChatFile, 'name' | 'mimeType'>): string {
  const extensionIndex = file.name.lastIndexOf('.');
  const extension = extensionIndex > 0 ? file.name.slice(extensionIndex + 1) : '';
  if (/^[a-z0-9]{1,12}$/i.test(extension)) return extension.toUpperCase();
  return MIME_TYPE_LABELS[file.mimeType.toLowerCase()] ?? 'FILE';
}
