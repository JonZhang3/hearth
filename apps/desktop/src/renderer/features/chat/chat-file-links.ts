import rehypeRaw from 'rehype-raw';
import remarkGfm from 'remark-gfm';
import remarkParse from 'remark-parse';
import remarkRehype from 'remark-rehype';
import { unified } from 'unified';

export interface ChatFileLink {
  path: string;
  sourcePath: string;
  relativePath?: string;
  line?: number;
  column?: number;
  openable: boolean;
}

interface MarkdownSyntaxNode {
  type?: string;
  tagName?: string;
  value?: string;
  properties?: Record<string, unknown>;
  children?: MarkdownSyntaxNode[];
}

const chatMarkdownSyntax = unified()
  .use(remarkParse)
  .use(remarkGfm)
  .use(remarkRehype, { allowDangerousHtml: true })
  .use(rehypeRaw);

/** Resolves Markdown destinations and inline path text against the active Workspace. */
export function resolveChatFileLink(value: string, workspacePath: string): ChatFileLink | undefined {
  const decoded = decodeLinkValue(value);
  if (!decoded || /^(?:https?|mailto|tel|data|blob|javascript):/i.test(decoded)) return undefined;
  const fragmentMatch = /#L(\d+)(?:C(\d+))?$/i.exec(decoded);
  const withoutFragment = (fragmentMatch ? decoded.slice(0, fragmentMatch.index) : decoded).split(/[?#]/, 1)[0] ?? '';
  const suffixMatch = /:(\d+)(?::(\d+))?$/.exec(withoutFragment);
  const path = normalizePath(suffixMatch ? withoutFragment.slice(0, suffixMatch.index) : withoutFragment);
  if (!looksLikePath(path)) return undefined;
  const line = positiveInteger(fragmentMatch?.[1] ?? suffixMatch?.[1]);
  const column = positiveInteger(fragmentMatch?.[2] ?? suffixMatch?.[2]);
  const root = normalizePath(workspacePath).replace(/\/$/, '');
  const absolute = isAbsolutePath(path) ? path : normalizeRelativePath(`${root}/${path}`);
  const comparableAbsolute = windowsPath(absolute) ? absolute.toLowerCase() : absolute;
  const comparableRoot = windowsPath(root) ? root.toLowerCase() : root;
  const insideWorkspace = comparableAbsolute === comparableRoot || comparableAbsolute.startsWith(`${comparableRoot}/`);
  const relativePath = insideWorkspace ? absolute.slice(root.length + 1) : undefined;
  return {
    path: isAbsolutePath(path) ? absolute : path,
    sourcePath: path,
    ...(relativePath ? { relativePath } : {}),
    ...(line ? { line } : {}),
    ...(column ? { column } : {}),
    openable: false,
  };
}

/** Applies one Runtime-confirmed Workspace path to a parsed file reference. */
export function confirmChatFileLink(target: ChatFileLink, relativePath: string, workspacePath: string): ChatFileLink {
  const normalizedRelativePath = normalizePath(relativePath);
  const root = normalizePath(workspacePath).replace(/\/$/, '');
  return {
    ...target,
    path: normalizeRelativePath(`${root}/${normalizedRelativePath}`),
    relativePath: normalizedRelativePath,
    openable: true,
  };
}

/** Extracts rendered Markdown links and inline-code references with the same syntax rules as Chat Markdown. */
export function extractChatFileLinks(content: string, workspacePath: string): ChatFileLink[] {
  const links: ChatFileLink[] = [];
  let root: MarkdownSyntaxNode;
  try {
    root = chatMarkdownSyntax.runSync(chatMarkdownSyntax.parse(content)) as MarkdownSyntaxNode;
  } catch {
    return links;
  }

  /** Walks the rendered tree so reference links and raw HTML anchors use their resolved href. */
  const visit = (node: MarkdownSyntaxNode, parent?: MarkdownSyntaxNode): void => {
    if (node.type === 'element' && node.tagName === 'a') {
      const href = node.properties?.href;
      const target = typeof href === 'string' ? resolveChatFileLink(href, workspacePath) : undefined;
      if (target) links.push(target);
    } else if (node.type === 'element' && node.tagName === 'code' && parent?.tagName !== 'pre') {
      const target = resolveChatFileLink(markdownNodeText(node).trim(), workspacePath);
      if (target) links.push(target);
    }
    for (const child of node.children ?? []) visit(child, node);
  };
  visit(root);
  return links;
}

/** Reads the text represented by one rendered Markdown syntax node. */
function markdownNodeText(node: MarkdownSyntaxNode): string {
  if (node.type === 'text') return node.value ?? '';
  return (node.children ?? []).map(markdownNodeText).join('');
}

/** Returns the shortest parent suffixes that distinguish files sharing the same name stem. */
export function buildChatFileParentSuffixes(filePaths: readonly string[]): Map<string, string> {
  const normalizedPaths = [...new Set(filePaths.map((path) => normalizePath(path)))];
  const groups = new Map<string, string[]>();
  for (const path of normalizedPaths) {
    const basename = path.split('/').filter(Boolean).at(-1);
    if (!basename) continue;
    const extensionIndex = basename.lastIndexOf('.');
    const groupKey = extensionIndex > 0 ? basename.slice(0, extensionIndex) : basename;
    const group = groups.get(groupKey) ?? [];
    group.push(path);
    groups.set(groupKey, group);
  }

  const suffixes = new Map<string, string>();
  for (const paths of groups.values()) {
    if (paths.length < 2) continue;
    const parentSegments = new Map(paths.map((path) => [path, path.split('/').filter(Boolean).slice(0, -1)]));
    for (const path of paths) {
      const segments = parentSegments.get(path) ?? [];
      let uniqueDepth = segments.length;
      for (let depth = 1; depth <= segments.length; depth += 1) {
        const candidate = segments.slice(-depth).join('/');
        const collision = paths.some((otherPath) => otherPath !== path
          && (parentSegments.get(otherPath) ?? []).slice(-depth).join('/') === candidate);
        if (!collision) {
          uniqueDepth = depth;
          break;
        }
      }
      if (segments.length > 0) {
        const depth = Math.min(segments.length, Math.max(uniqueDepth, 2));
        suffixes.set(path, segments.slice(-depth).join('/'));
      }
    }
  }
  return suffixes;
}

function decodeLinkValue(value: string): string {
  const trimmed = value.trim()
    .replace(/^<(.+)>$/, '$1')
    .replace(/^['"`]|['"`]$/g, '');
  try {
    const withoutScheme = trimmed.replace(/^file:\/\/(?:localhost)?/i, '');
    return decodeURIComponent(withoutScheme);
  } catch {
    return trimmed.replace(/^file:\/\/(?:localhost)?/i, '');
  }
}

function normalizePath(value: string): string {
  const slashes = value.replaceAll('\\', '/');
  const unc = slashes.startsWith('//');
  const normalized = slashes.replace(/\/{2,}/g, '/');
  return unc ? `/${normalized}` : normalized;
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
  return value.startsWith('/') || /^[A-Za-z]:\//.test(value) || value.startsWith('//');
}

function windowsPath(value: string): boolean {
  return /^[A-Za-z]:\//.test(value) || value.startsWith('//');
}

function looksLikePath(value: string): boolean {
  return isAbsolutePath(value) || value.startsWith('./') || value.startsWith('../') || /(?:^|\/)[^/]+\.[A-Za-z0-9]{1,12}$/.test(value);
}

function positiveInteger(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const parsed = Number.parseInt(value, 10);
  return parsed > 0 ? parsed : undefined;
}
