export interface ChatFileLink {
  path: string;
  relativePath?: string;
  line?: number;
  column?: number;
  openable: boolean;
}

/** Resolves Markdown destinations and inline path text against the active Workspace. */
export function resolveChatFileLink(value: string, workspacePath: string): ChatFileLink | undefined {
  const decoded = decodeLinkValue(value);
  if (!decoded || /^(?:https?|mailto|tel):/i.test(decoded)) return undefined;
  const fragmentMatch = /#L(\d+)(?:C(\d+))?$/i.exec(decoded);
  const withoutFragment = fragmentMatch ? decoded.slice(0, fragmentMatch.index) : decoded;
  const suffixMatch = /:(\d+)(?::(\d+))?$/.exec(withoutFragment);
  const path = normalizePath(suffixMatch ? withoutFragment.slice(0, suffixMatch.index) : withoutFragment);
  if (!looksLikePath(path)) return undefined;
  const line = positiveInteger(fragmentMatch?.[1] ?? suffixMatch?.[1]);
  const column = positiveInteger(fragmentMatch?.[2] ?? suffixMatch?.[2]);
  const root = normalizePath(workspacePath).replace(/\/$/, '');
  const absolute = isAbsolutePath(path) ? path : normalizeRelativePath(`${root}/${path}`);
  const insideWorkspace = absolute === root || absolute.startsWith(`${root}/`);
  const relativePath = insideWorkspace ? absolute.slice(root.length + 1) : undefined;
  return { path: absolute, ...(relativePath ? { relativePath } : {}), ...(line ? { line } : {}), ...(column ? { column } : {}), openable: Boolean(relativePath) };
}

function decodeLinkValue(value: string): string {
  const trimmed = value.trim().replace(/^['"`]|['"`]$/g, '');
  try {
    return decodeURIComponent(trimmed.replace(/^file:\/\//i, ''));
  } catch {
    return trimmed.replace(/^file:\/\//i, '');
  }
}

function normalizePath(value: string): string {
  return value.replaceAll('\\', '/').replace(/\/{2,}/g, '/');
}

function normalizeRelativePath(value: string): string {
  const prefix = value.startsWith('/') ? '/' : '';
  const parts: string[] = [];
  for (const part of value.split('/')) {
    if (!part || part === '.') continue;
    if (part === '..') parts.pop();
    else parts.push(part);
  }
  return `${prefix}${parts.join('/')}`;
}

function isAbsolutePath(value: string): boolean {
  return value.startsWith('/') || /^[A-Za-z]:\//.test(value);
}

function looksLikePath(value: string): boolean {
  return isAbsolutePath(value) || value.startsWith('./') || value.startsWith('../') || /(?:^|\/)[^/]+\.[A-Za-z0-9]{1,12}$/.test(value);
}

function positiveInteger(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const parsed = Number.parseInt(value, 10);
  return parsed > 0 ? parsed : undefined;
}
