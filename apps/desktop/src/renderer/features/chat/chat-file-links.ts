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
  pathKind?: 'file' | 'directory';
  /** Unconfirmed inline directory probes must not displace explicit references. */
  directoryProbe?: boolean;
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

const INLINE_CODE_POSITION_SUFFIX_PATTERN = /:\d+(?::\d+)?$/;
const INLINE_CODE_PATH_SEPARATOR_PATTERN = /[\\/]/;
const INLINE_CODE_FILE_EXTENSION_PATTERN = /\.[A-Za-z0-9_-]+$/;
const POSIX_FILESYSTEM_ROOT_PATTERN =
  /^\/(?:Applications|Library|System|Users|Volumes|bin|dev|etc|home|opt|private|proc|root|run|sbin|srv|sys|tmp|usr|var)(?:\/|$)/;
const NUMERIC_DOTTED_PATTERN = /^\d+(?:\.\d+)+$/;
const GENERIC_HOSTNAME_TLDS = new Set([
  'ai',
  'app',
  'biz',
  'cc',
  'chat',
  'cloud',
  'co',
  'com',
  'dev',
  'edu',
  'gg',
  'gov',
  'info',
  'io',
  'link',
  'me',
  'mil',
  'net',
  'online',
  'org',
  'site',
  'store',
  'tech',
  'tv',
  'xyz',
]);
const COUNTRY_HOSTNAME_TLDS = new Set([
  'at',
  'au',
  'be',
  'br',
  'ca',
  'ch',
  'cn',
  'cz',
  'de',
  'dk',
  'es',
  'eu',
  'fi',
  'fr',
  'hk',
  'ie',
  'it',
  'jp',
  'kr',
  'mx',
  'nl',
  'no',
  'nz',
  'pl',
  'pt',
  'ru',
  'se',
  'sg',
  'tr',
  'uk',
  'us',
]);

/** Resolves Markdown destinations and inline path text against the active Workspace. */
export function resolveChatFileLink(
  value: string,
  workspacePath: string,
): ChatFileLink | undefined {
  const decoded = decodeLinkValue(value);
  if (!decoded || /^(?:https?|mailto|tel|data|blob|javascript):/i.test(decoded)) return undefined;
  const fragmentMatch = /#L(\d+)(?:C(\d+))?$/i.exec(decoded);
  const withoutFragment =
    (fragmentMatch ? decoded.slice(0, fragmentMatch.index) : decoded).split(/[?#]/, 1)[0] ?? '';
  const suffixMatch = /:(\d+)(?::(\d+))?$/.exec(withoutFragment);
  const path = normalizePath(
    suffixMatch ? withoutFragment.slice(0, suffixMatch.index) : withoutFragment,
  );
  if (!looksLikePath(path)) return undefined;
  const line = positiveInteger(fragmentMatch?.[1] ?? suffixMatch?.[1]);
  const column = positiveInteger(fragmentMatch?.[2] ?? suffixMatch?.[2]);
  const root = normalizePath(workspacePath).replace(/\/$/, '');
  const absolute = isAbsolutePath(path) ? path : normalizeRelativePath(`${root}/${path}`);
  const comparableAbsolute = windowsPath(absolute) ? absolute.toLowerCase() : absolute;
  const comparableRoot = windowsPath(root) ? root.toLowerCase() : root;
  const insideWorkspace =
    comparableAbsolute === comparableRoot || comparableAbsolute.startsWith(`${comparableRoot}/`);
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

/** Resolves only inline code with enough syntax to be an intentional file reference. */
export function resolveChatInlineCodeFileLink(
  value: string,
  workspacePath: string,
): ChatFileLink | undefined {
  const candidate = inlineCodeFilePathCandidate(value, workspacePath);
  return candidate ? resolveChatFileLink(candidate, workspacePath) : undefined;
}

/** Probes plain relative directory names without treating unconfirmed code as a file tag. */
export function resolveChatDirectoryCandidate(
  value: string,
  workspacePath: string,
): ChatFileLink | undefined {
  const candidate = decodeLinkValue(value);
  if (!/^[\p{L}\p{N}_-]+(?:[\/][\p{L}\p{N}_.-]+)*[\/]?$/u.test(candidate)) return undefined;
  return resolveChatFileLink(`./${candidate}`, workspacePath);
}

/** Applies one Runtime-confirmed Workspace path to a parsed file reference. */
export function confirmChatFileLink(
  target: ChatFileLink,
  relativePath: string,
  workspacePath: string,
  pathKind: 'file' | 'directory' = 'file',
): ChatFileLink {
  const normalizedRelativePath = normalizePath(relativePath);
  const root = normalizePath(workspacePath).replace(/\/$/, '');
  return {
    ...target,
    path: normalizeRelativePath(`${root}/${normalizedRelativePath}`),
    relativePath: normalizedRelativePath,
    pathKind,
    openable: pathKind === 'file',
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
      const target =
        typeof href === 'string'
          ? (resolveChatFileLink(href, workspacePath) ??
            resolveChatDirectoryCandidate(href, workspacePath))
          : undefined;
      if (target) links.push(target);
    } else if (node.type === 'element' && node.tagName === 'code' && parent?.tagName !== 'pre') {
      const value = markdownNodeText(node);
      const target = resolveChatInlineCodeFileLink(value, workspacePath);
      if (target) links.push(target);
      else {
        const directory = resolveChatDirectoryCandidate(value, workspacePath);
        if (directory) links.push({ ...directory, directoryProbe: true });
      }
    }
    for (const child of node.children ?? []) visit(child, node);
  };
  visit(root);
  return links;
}

/** Keeps explicit references ahead of speculative directory probes within the RPC limit. */
export function chatFileReferencePaths(links: readonly ChatFileLink[]): string[] {
  const paths = new Set<string>();
  for (const directoryProbe of [false, true]) {
    for (const link of links) {
      if (Boolean(link.directoryProbe) === directoryProbe && link.relativePath)
        paths.add(link.relativePath);
    }
  }
  return [...paths].slice(0, 100);
}

/** Batches explicit external references separately from Workspace-relative resolution. */
export function chatExternalReferencePaths(links: readonly ChatFileLink[]): string[] {
  return [
    ...new Set(
      links
        .filter((link) => !link.relativePath && isAbsolutePath(link.path))
        .map((link) => link.path),
    ),
  ].slice(0, 100);
}

/** Native type metadata affects presentation only; external files still require access authorization. */
export function confirmChatExternalFileLink(
  target: ChatFileLink,
  pathKind: 'file' | 'directory' | null | undefined,
): ChatFileLink {
  return !target.relativePath && pathKind ? { ...target, pathKind, openable: false } : target;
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
    const parentSegments = new Map(
      paths.map((path) => [path, path.split('/').filter(Boolean).slice(0, -1)]),
    );
    for (const path of paths) {
      const segments = parentSegments.get(path) ?? [];
      let uniqueDepth = segments.length;
      for (let depth = 1; depth <= segments.length; depth += 1) {
        const candidate = segments.slice(-depth).join('/');
        const collision = paths.some(
          (otherPath) =>
            otherPath !== path &&
            (parentSegments.get(otherPath) ?? []).slice(-depth).join('/') === candidate,
        );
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
  const trimmed = value
    .trim()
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
  return (
    isAbsolutePath(value) ||
    value.startsWith('./') ||
    value.startsWith('../') ||
    /(?:^|\/)[^/]+\.[A-Za-z0-9]{1,12}$/.test(value)
  );
}

function inlineCodeFilePathCandidate(value: string, workspacePath: string): string | undefined {
  const candidate = value.trim();
  if (!candidate || /\s/.test(candidate) || candidate.includes('`') || /[*?[\]{}]/.test(candidate))
    return undefined;

  const hasPosition = INLINE_CODE_POSITION_SUFFIX_PATTERN.test(candidate);
  if (!hasPosition && !INLINE_CODE_PATH_SEPARATOR_PATTERN.test(candidate)) return undefined;

  const withoutPosition = candidate.replace(INLINE_CODE_POSITION_SUFFIX_PATTERN, '');
  const basename = withoutPosition.split(/[\\/]/).at(-1) ?? '';
  const hasFileExtension = INLINE_CODE_FILE_EXTENSION_PATTERN.test(basename);
  const explicitPath =
    candidate.startsWith('./') ||
    candidate.startsWith('../') ||
    /^[A-Za-z]:[\\/]/.test(candidate) ||
    candidate.startsWith('\\\\');
  if (explicitPath) return candidate;

  if (candidate.startsWith('/')) {
    const normalizedCandidate = normalizePath(withoutPosition);
    const normalizedWorkspace = normalizePath(workspacePath).replace(/\/$/, '');
    const insideWorkspace =
      normalizedCandidate === normalizedWorkspace ||
      normalizedCandidate.startsWith(`${normalizedWorkspace}/`);
    if (
      insideWorkspace ||
      POSIX_FILESYSTEM_ROOT_PATTERN.test(normalizedCandidate) ||
      hasPosition ||
      hasFileExtension
    )
      return candidate;
    return undefined;
  }

  const firstSegment = withoutPosition.split(/[\\/]/, 1)[0] ?? withoutPosition;
  if (looksLikeHostname(firstSegment, hasPosition)) return undefined;

  if (!hasPosition && !hasFileExtension) return undefined;
  return candidate;
}

function looksLikeHostname(value: string, hasPosition: boolean): boolean {
  if (value.startsWith('.')) return false;
  const lowered = value.toLowerCase();
  if (lowered === 'localhost' || NUMERIC_DOTTED_PATTERN.test(value)) return true;
  const labels = lowered.split('.');
  const topLevelDomain = labels.at(-1);
  if (labels.length < 2 || !topLevelDomain) return false;
  if (GENERIC_HOSTNAME_TLDS.has(topLevelDomain)) return true;
  return !hasPosition && COUNTRY_HOSTNAME_TLDS.has(topLevelDomain);
}

function positiveInteger(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const parsed = Number.parseInt(value, 10);
  return parsed > 0 ? parsed : undefined;
}
