import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import { browserWebsiteUrl, opensInSystemBrowser } from '../browser/browser-link';
import { MarkdownDiffBlock } from './markdown-diff-block';
import { userErrorMessage } from '../../user-error-message';
import { toast } from '@hearth/ui/components/sonner';
import { useAppStore } from '../../store/app-store';
import { FileOpenInActions } from '../files/file-open-in-actions';
import { resolveFileExplorerOpenInState } from '../files/file-explorer-open-in';
import {
  createContext,
  useContext,
  memo,
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import ReactMarkdown, { defaultUrlTransform } from 'react-markdown';
import rehypeKatex from 'rehype-katex';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize, { defaultSchema } from 'rehype-sanitize';
import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import remarkParse from 'remark-parse';
import { unified } from 'unified';
import {
  Attachment01Icon,
  BrowserIcon,
  Copy01Icon,
  CopyLinkIcon,
  File01Icon,
  LinkSquare01Icon,
  TextWrapIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useTranslation } from 'react-i18next';

import { CodeBlock } from '@hearth/ui/components/agents/code-block';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuSeparator,
  ContextMenuItem,
  ContextMenuTrigger,
  ContextMenuShortcut,
} from '@hearth/ui/components/context-menu';
import { Popover, PopoverAnchor, PopoverContent } from '@hearth/ui/components/popover';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { Toggle } from '@hearth/ui/components/toggle';
import { cn } from '@hearth/ui/lib/utils';
import type {
  FileReferenceResolution,
  ChatContext,
  ChatDraftDocument,
  ThreadId,
  WorkspaceId,
} from '@hearth/contracts';

import { WebsiteLinkLabel } from '../../components/website-link-label';
import { WebsiteLinkIcon } from '../../components/website-link-icon';
import { FileTypeIcon } from '../../components/file-type-icon';
import { ChatFileReferenceLabel } from './chat-file-reference-label';
import { useChatCodeScrollLeft, useChatCodeWrapIds } from './chat-disclosure';
import {
  chatFileReferencePaths,
  chatExternalReferencePaths,
  confirmChatExternalFileLink,
  confirmChatFileLink,
  extractChatFileLinks,
  resolveChatFileLink,
  resolveChatDirectoryCandidate,
  resolveChatInlineCodeFileLink,
  type ChatFileLink,
} from './chat-file-links';
import { resolveInlineRanges, resolveInlineSkills } from './chat-composer-document';
import { ChatSkillChip } from './chat-skill-chip';

interface ChatMarkdownProps {
  content: string;
  streaming: boolean;
  threadId?: ThreadId;
  codeBlockStateKey?: string;
  codeBlockVariant?: 'default' | 'compact';
  workspaceId?: WorkspaceId;
  workspacePath?: string;
  document?: ChatDraftDocument;
  onOpenFile: (relativePath: string, line?: number, column?: number) => void;
}

const CHAT_MARKDOWN_SANITIZE_SCHEMA = {
  ...defaultSchema,
  protocols: {
    ...defaultSchema.protocols,
    href: [...(defaultSchema.protocols?.href ?? []), 'file', 'chat-reference', 'chat-skill'],
  },
};

export interface StreamingMarkdownBlock {
  start: number;
  end: number;
  content: string;
  mutable: boolean;
}

interface StreamingMarkdownCacheEntry {
  content: string;
  blocks: StreamingMarkdownBlock[];
  bytes: number;
}

const STREAMING_MARKDOWN_CACHE_LIMIT = 200;
let streamingMarkdownBytes = 0;
const streamingMarkdownCache = new Map<string, StreamingMarkdownCacheEntry>();
const streamingMarkdownParser = unified().use(remarkParse).use(remarkGfm).use(remarkMath);

function parseStreamingMarkdownSuffix(
  content: string,
  baseOffset: number,
): StreamingMarkdownBlock[] {
  const root = streamingMarkdownParser.parse(content) as MarkdownAstNode;
  const children = root.children ?? [];
  if (children.length === 0)
    return content
      ? [{ start: baseOffset, end: baseOffset + content.length, content, mutable: true }]
      : [];
  const starts = children.map((node, index) =>
    index === 0 ? 0 : (node.position?.start?.offset ?? 0),
  );
  return starts.map((start, index) => {
    const end = starts[index + 1] ?? content.length;
    return {
      start: baseOffset + start,
      end: baseOffset + end,
      content: content.slice(start, end),
      mutable: index === starts.length - 1,
    };
  });
}

/** Reuses completed top-level Markdown blocks and reparses only the mutable suffix. */
export function streamingMarkdownBlocks(key: string, content: string): StreamingMarkdownBlock[] {
  const previous = streamingMarkdownCache.get(key);
  if (previous?.content === content) return previous.blocks;
  let blocks: StreamingMarkdownBlock[];
  if (previous && content.startsWith(previous.content) && previous.blocks.length > 0) {
    const mutableStart = previous.blocks.at(-1)!.start;
    blocks = [
      ...previous.blocks.slice(0, -1),
      ...parseStreamingMarkdownSuffix(content.slice(mutableStart), mutableStart),
    ];
  } else {
    blocks = parseStreamingMarkdownSuffix(content, 0);
  }
  if (previous) streamingMarkdownBytes -= previous.bytes;
  streamingMarkdownCache.delete(key);
  const bytes =
    (key.length + content.length + blocks.reduce((sum, block) => sum + block.content.length, 0)) *
      2 +
    blocks.length * 64;
  if (bytes <= 256 * 1024) {
    streamingMarkdownCache.set(key, { content, blocks, bytes });
    streamingMarkdownBytes += bytes;
  }
  while (
    streamingMarkdownCache.size > STREAMING_MARKDOWN_CACHE_LIMIT ||
    streamingMarkdownBytes > 8 * 1024 * 1024
  ) {
    const oldest = streamingMarkdownCache.keys().next().value as string | undefined;
    if (!oldest) break;
    streamingMarkdownBytes -= streamingMarkdownCache.get(oldest)!.bytes;
    streamingMarkdownCache.delete(oldest);
  }
  return blocks;
}

/** Renders safe Chat Markdown with Workspace-aware file navigation. */
export function ChatMarkdown(props: ChatMarkdownProps) {
  const { content, codeBlockStateKey, document, streaming } = props;
  // Cross-block references, footnotes and raw HTML require one parser context.
  const needsDocumentContext = Boolean(document) || /\[[^\]\n]*\](?!\()|<\/?[a-zA-Z]/.test(content);
  const blocks = useMemo(
    () =>
      codeBlockStateKey && !needsDocumentContext
        ? streamingMarkdownBlocks(codeBlockStateKey, content)
        : [{ start: 0, end: content.length, content, mutable: true }],
    [codeBlockStateKey, content, needsDocumentContext],
  );
  return (
    <div className="markdown-preview prose prose-sm max-w-none break-words text-foreground dark:prose-invert prose-pre:bg-transparent prose-pre:p-0">
      {blocks.map((block) => (
        <ChatMarkdownBlock
          key={`${props.workspaceId}:${block.start}`}
          {...props}
          content={block.content}
          sourceOffset={block.start}
          streaming={streaming && block.mutable}
        />
      ))}
    </div>
  );
}

const ChatMarkdownBlock = memo(function ChatMarkdownBlock({
  content,
  streaming,
  threadId,
  codeBlockStateKey,
  codeBlockVariant = 'default',
  workspaceId,
  workspacePath,
  document,
  onOpenFile,
  sourceOffset,
}: ChatMarkdownProps & { sourceOffset: number }) {
  const inlineRanges = useMemo(() => resolveInlineRanges(content, document), [content, document]);
  const inlineSkills = useMemo(() => resolveInlineSkills(content, document), [content, document]);
  const referencedContexts = useMemo(
    () => new Map((document?.contexts ?? []).map((context) => [context.id, context])),
    [document?.contexts],
  );
  const referencePlugin = useMemo(
    () => createChatReferencePlugin(content, document),
    [content, document],
  );
  const parsedFileLinks = useMemo(
    () =>
      workspacePath && !streaming
        ? [
            ...inlineRanges.flatMap(({ contextId }) => {
              const context = referencedContexts.get(contextId);
              return context?.kind === 'file' ? [chatContextFileLink(context, workspacePath)] : [];
            }),
            ...extractChatFileLinks(content, workspacePath),
          ]
        : [],
    [content, inlineRanges, referencedContexts, streaming, workspacePath],
  );
  const requestedPaths = useMemo(() => chatFileReferencePaths(parsedFileLinks), [parsedFileLinks]);
  const externalPaths = useMemo(
    () => chatExternalReferencePaths(parsedFileLinks),
    [parsedFileLinks],
  );
  const [externalPathKinds, setExternalPathKinds] = useState<
    Map<string, 'file' | 'directory' | null>
  >(() => new Map());

  useEffect(() => {
    if (streaming || !workspaceId || externalPaths.length === 0) return;
    let active = true;
    void window.hearth.files.external
      .inspect(workspaceId, externalPaths)
      .then((metadata) => {
        if (active)
          setExternalPathKinds(new Map(metadata.map(({ path, pathKind }) => [path, pathKind])));
      })
      .catch(() => {
        if (active) setExternalPathKinds(new Map());
      });
    return () => {
      active = false;
    };
  }, [externalPaths, streaming, workspaceId]);
  const [resolvedPaths, setResolvedPaths] = useState<Map<string, FileReferenceResolution>>(
    () => new Map(),
  );

  useEffect(() => {
    if (streaming || !workspaceId || requestedPaths.length === 0) return;
    let active = true;
    void window.hearth.files
      .resolveReferences(workspaceId, requestedPaths)
      .then((resolutions) => {
        if (!active) return;
        setResolvedPaths(
          new Map(resolutions.map((resolution) => [resolution.requestedPath, resolution])),
        );
      })
      .catch(() => {
        if (active)
          setResolvedPaths(
            new Map(
              requestedPaths.map((path) => [path, { requestedPath: path, resolvedPath: null }]),
            ),
          );
      });
    return () => {
      active = false;
    };
  }, [requestedPaths, streaming, workspaceId]);

  const fileTag = (
    target: ChatFileLink,
    children: ReactNode,
    inlineCode = false,
    referenceLabel?: string,
  ) => (
    <MarkdownFileTag
      target={materializeChatFileLink(
        confirmChatExternalFileLink(target, externalPathKinds.get(target.path)),
        resolvedPaths,
        workspacePath,
      )}
      workspaceId={workspaceId}
      workspacePath={workspacePath}
      inlineCode={inlineCode}
      referenceLabel={referenceLabel}
      unavailable={Boolean(
        target.relativePath &&
        resolvedPaths.has(target.relativePath) &&
        !resolvedPaths.get(target.relativePath)?.resolvedPath,
      )}
      onOpenFile={onOpenFile}
    >
      {children}
    </MarkdownFileTag>
  );

  const renderLink = (href: string | undefined, children: ReactNode) => {
    const skill = inlineSkills.find((range) => href === `chat-skill:${range.start}`);
    if (skill) return <ChatSkillChip invocation={skill.invocation} />;
    const context = chatReferenceContext(href, referencedContexts);
    if (context) {
      if (context.kind !== 'file') return <InlineChatReference context={context} />;
      return fileTag(chatContextFileLink(context, workspacePath), children, false, context.label);
    }
    const target = href && workspacePath ? resolveChatFileLink(href, workspacePath) : undefined;
    const directory =
      !target && href && workspacePath
        ? resolveChatDirectoryCandidate(href, workspacePath)
        : undefined;
    if (
      directory &&
      materializeChatFileLink(directory, resolvedPaths, workspacePath).pathKind === 'directory'
    )
      return fileTag(directory, children);
    return target ? (
      fileTag(target, children)
    ) : (
      <ExternalMarkdownLink href={href}>{children}</ExternalMarkdownLink>
    );
  };

  return (
    <MarkdownBlockContext.Provider
      value={{ streaming, threadId, codeBlockStateKey, codeBlockVariant, sourceOffset }}
    >
      <MarkdownLinkContext.Provider value={renderLink}>
        <ReactMarkdown
          urlTransform={(url) =>
            url.startsWith('file:') ||
            url.startsWith('chat-reference:') ||
            url.startsWith('chat-skill:')
              ? url
              : defaultUrlTransform(url)
          }
          remarkPlugins={[remarkGfm, remarkBreaks, remarkMath, referencePlugin]}
          rehypePlugins={[rehypeRaw, [rehypeSanitize, CHAT_MARKDOWN_SANITIZE_SCHEMA], rehypeKatex]}
          components={{
            a: MarkdownLink,
            pre: MarkdownPre,
            code: ({ className, children }) => {
              const inLink = useContext(FileLinkLabelContext);
              if (inLink)
                return <code className={cn('markdown-inline-code', className)}>{children}</code>;
              const value = plainText(children).replace(/\n$/, '');
              const target = workspacePath
                ? resolveChatInlineCodeFileLink(value, workspacePath)
                : undefined;
              const directory =
                !target && workspacePath
                  ? resolveChatDirectoryCandidate(value, workspacePath)
                  : undefined;
              return target ? (
                fileTag(target, children, true)
              ) : directory &&
                materializeChatFileLink(directory, resolvedPaths, workspacePath).pathKind ===
                  'directory' ? (
                fileTag(directory, children, true)
              ) : (
                <code className={cn('markdown-inline-code', className)}>{children}</code>
              );
            },
            table: ({ children }) => (
              <div className="app-scrollbar my-4 overflow-x-auto">
                <table>{children}</table>
              </div>
            ),
            details: ({ children, ...props }) => (
              <details
                {...props}
                className="group my-3 rounded-lg border border-edge px-3 open:pb-3"
              >
                {children}
              </details>
            ),
            summary: ({ children, ...props }) => (
              <summary
                {...props}
                className="select-none py-2 font-medium marker:text-muted-foreground"
              >
                {children}
              </summary>
            ),
            input: ({ type, ...props }) =>
              type === 'checkbox' ? (
                <input {...props} type="checkbox" disabled aria-readonly="true" />
              ) : (
                <input {...props} type={type} />
              ),
          }}
        >
          {content}
        </ReactMarkdown>
      </MarkdownLinkContext.Provider>
    </MarkdownBlockContext.Provider>
  );
});

const FileLinkLabelContext = createContext(false);

const MarkdownLinkContext = createContext<
  ((href: string | undefined, children: ReactNode) => ReactNode) | null
>(null);

/** Keep the component type stable while the surrounding Markdown and link metadata change. */
function MarkdownLink({ href, children }: { href?: string; children?: ReactNode }) {
  const renderLink = useContext(MarkdownLinkContext);
  return renderLink ? (
    renderLink(href, children)
  ) : (
    <ExternalMarkdownLink href={href}>{children}</ExternalMarkdownLink>
  );
}

const MarkdownBlockContext = createContext<{
  streaming: boolean;
  threadId?: ThreadId;
  codeBlockStateKey?: string;
  codeBlockVariant?: 'default' | 'compact';
  sourceOffset: number;
}>({ streaming: false, sourceOffset: 0 });

/** A stable component type preserves code controls when a prefix or completion status changes. */
function MarkdownPre({ children, node }: { children?: ReactNode; node?: unknown }) {
  const { streaming, threadId, codeBlockStateKey, codeBlockVariant, sourceOffset } =
    useContext(MarkdownBlockContext);
  const block = parseChatCodeBlockNode(node);
  if (codeBlockVariant !== 'compact' && block && /^(diff|patch)$/i.test(block.language))
    return (
      <MarkdownDiffBlock
        code={block.code}
        threadId={threadId}
        stateId={
          codeBlockStateKey
            ? `${codeBlockStateKey}:${sourceOffset + block.sourceOffset}`
            : undefined
        }
      />
    );
  return block ? (
    <MarkdownCodeBlock
      code={block.code}
      language={block.language}
      compact={codeBlockVariant === 'compact'}
      streaming={streaming}
      threadId={threadId}
      stateId={
        codeBlockStateKey ? `${codeBlockStateKey}:${sourceOffset + block.sourceOffset}` : undefined
      }
    />
  ) : (
    <pre>{children}</pre>
  );
}

/** Uses only Runtime-confirmed paths as openable file targets. */
function materializeChatFileLink(
  target: ChatFileLink,
  resolvedPaths: ReadonlyMap<string, FileReferenceResolution>,
  workspacePath?: string,
): ChatFileLink {
  if (!target.relativePath || !workspacePath) return target;
  const resolution = resolvedPaths.get(target.relativePath);
  if (!resolution?.resolvedPath) return { ...target, path: target.sourcePath, openable: false };
  return confirmChatFileLink(
    target,
    resolution.resolvedPath,
    workspacePath,
    resolution.pathKind ?? target.pathKind,
  );
}

/** Extracts Markdown text without serializing React element objects. */
function plainText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(plainText).join('');
  if (node && typeof node === 'object' && 'props' in node) {
    return plainText((node as { props: { children?: ReactNode } }).props.children);
  }
  return '';
}

interface MarkdownAstNode {
  type?: string;
  tagName?: string;
  value?: string;
  url?: string;
  data?: Record<string, unknown>;
  properties?: { className?: unknown };
  children?: MarkdownAstNode[];
  position?: {
    start?: { offset?: number; line?: number };
    end?: { offset?: number; line?: number };
  };
}

const CHAT_REFERENCE_SCHEME = 'chat-reference:';

/** Turns persisted Composer reference ranges into semantic Markdown links without guessing from visible text. */
export function createChatReferencePlugin(content: string, document?: ChatDraftDocument) {
  const contexts = new Map((document?.contexts ?? []).map((context) => [context.id, context]));
  const ranges = [
    ...resolveInlineRanges(content, document).map((range) => ({
      ...range,
      text: `@${contexts.get(range.contextId)!.label}`,
      url: `${CHAT_REFERENCE_SCHEME}${encodeURIComponent(range.contextId)}`,
    })),
    ...resolveInlineSkills(content, document).map((range) => ({
      ...range,
      text: `/${range.invocation}`,
      url: `chat-skill:${range.start}`,
    })),
  ].sort((a, b) => a.start - b.start);
  return () => (tree: MarkdownAstNode) => {
    const visit = (parent: MarkdownAstNode): void => {
      if (!parent.children) return;
      parent.children = parent.children.flatMap((node) => {
        if (node.type === 'text' && typeof node.value === 'string')
          return splitReferenceTextNode(node, ranges);
        if (node.type !== 'link' && node.type !== 'code' && node.type !== 'inlineCode') visit(node);
        return [node];
      });
    };
    visit(tree);
  };
}

function splitReferenceTextNode(
  node: MarkdownAstNode,
  ranges: Array<{ start: number; end: number; text: string; url: string }>,
): MarkdownAstNode[] {
  const start = node.position?.start?.offset;
  const end = node.position?.end?.offset;
  if (start === undefined || end === undefined || !node.value) return [node];
  const matches = ranges.filter((range) => range.start >= start && range.end <= end);
  if (!matches.length) return [node];
  const result: MarkdownAstNode[] = [];
  let cursor = 0;
  for (const match of matches) {
    const relativeStart = match.start - start;
    const relativeEnd = match.end - start;
    if (node.value.slice(relativeStart, relativeEnd) !== match.text) continue;
    if (relativeStart > cursor)
      result.push({ type: 'text', value: node.value.slice(cursor, relativeStart) });
    result.push({
      type: 'link',
      url: match.url,
      children: [{ type: 'text', value: node.value.slice(relativeStart, relativeEnd) }],
    });
    cursor = relativeEnd;
  }
  if (!result.length) return [node];
  if (cursor < node.value.length) result.push({ type: 'text', value: node.value.slice(cursor) });
  return result;
}

function chatReferenceContext(
  href: string | undefined,
  contexts: ReadonlyMap<string, ChatContext>,
): ChatContext | undefined {
  if (!href?.startsWith(CHAT_REFERENCE_SCHEME)) return undefined;
  try {
    return contexts.get(decodeURIComponent(href.slice(CHAT_REFERENCE_SCHEME.length)));
  } catch {
    return undefined;
  }
}

/** Builds a Runtime-resolved target even for directory references that path heuristics intentionally reject. */
function chatContextFileLink(context: ChatContext, workspacePath?: string): ChatFileLink {
  const inferred = workspacePath ? resolveChatFileLink(context.label, workspacePath) : undefined;
  if (inferred) return { ...inferred, pathKind: context.pathKind };
  return {
    pathKind: context.pathKind,
    path: context.label,
    sourcePath: context.label,
    relativePath: context.label,
    openable: false,
  };
}

function InlineChatReference({ context }: { context: ChatContext }) {
  return (
    <span
      title={context.label}
      className="not-prose inline-flex max-w-full items-baseline gap-1 align-baseline font-mono text-[length:var(--ui-font-size)] leading-none text-primary"
    >
      <HugeiconsIcon icon={Attachment01Icon} className="size-[1em] shrink-0 self-center" aria-hidden="true" />
      <span className="max-w-[30ch] truncate">{context.label}</span>
    </span>
  );
}

/** Extracts every fenced code block before inline-code rendering can alter it. */
export function parseChatCodeBlockNode(
  node: unknown,
): { code: string; language: string; sourceOffset: number } | undefined {
  if (!node || typeof node !== 'object') return undefined;
  const pre = node as MarkdownAstNode;
  const codeNode = pre.children?.find(
    (child) => child.type === 'element' && child.tagName === 'code',
  );
  if (!codeNode) return undefined;
  const className = Array.isArray(codeNode.properties?.className)
    ? codeNode.properties.className.find((value): value is string => typeof value === 'string')
    : typeof codeNode.properties?.className === 'string'
      ? codeNode.properties.className
      : '';
  const language = /(?:^|\s)language-([\w-]+)/.exec(className ?? '')?.[1] ?? 'text';
  const text = (current: MarkdownAstNode): string =>
    current.type === 'text' ? (current.value ?? '') : (current.children?.map(text).join('') ?? '');
  return {
    code: text(codeNode).replace(/\n$/, ''),
    language,
    sourceOffset: codeNode.position?.start?.offset ?? codeNode.position?.start?.line ?? 0,
  };
}

function MarkdownFileTag({
  target,
  workspaceId,
  workspacePath,
  inlineCode,
  referenceLabel,
  unavailable,
  onOpenFile,
  children,
}: {
  target: ChatFileLink;
  workspaceId?: WorkspaceId;
  workspacePath?: string;
  inlineCode?: boolean;
  referenceLabel?: string;
  unavailable?: boolean;
  onOpenFile: ChatMarkdownProps['onOpenFile'];
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const [pathOpen, setPathOpen] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const applications = useAppStore((state) => state.availableExternalApplications);
  const preferred = useAppStore((state) => state.defaultExternalApplicationId);
  const applicationsLoading = useAppStore((state) => state.externalApplicationsLoading);
  const applicationsError = useAppStore((state) => state.externalApplicationsError);
  const loadApplications = useAppStore((state) => state.loadExternalApplications);
  const external = !target.relativePath && /^(?:\/|[A-Za-z]:[\\/])/.test(target.path);
  const canOpen = Boolean(
    workspaceId &&
    !unavailable &&
    target.pathKind !== 'directory' &&
    (external || target.relativePath),
  );
  const fullPath =
    external || target.openable
      ? target.path
      : workspacePath && target.relativePath
        ? `${workspacePath.replace(/[\\/]$/, '')}/${target.relativePath}`
        : target.path;
  const location = target.line ? `:${target.line}${target.column ? `:${target.column}` : ''}` : '';
  const isCurrent = () =>
    Boolean(workspaceId && useAppStore.getState().workspaceSessions[workspaceId]);
  const resolve = async () => {
    if (!workspaceId || !target.relativePath || !workspacePath)
      throw new Error(t('chatFileLink.notFound'));
    const [result] = await window.hearth.files.resolveReferences(workspaceId, [
      target.relativePath,
    ]);
    if (!result?.resolvedPath || result.pathKind === 'directory')
      throw new Error(t('chatFileLink.notFound'));
    return result.resolvedPath;
  };
  const open = () => {
    if (!canOpen || !isCurrent()) return;
    setPathOpen(false);
    void (async () => {
      if (external && workspaceId)
        await navigateWorkspace(workspaceId, () =>
          useAppStore
            .getState()
            .openExternalFile(
              target.path,
              target.line ? { line: target.line, column: target.column } : undefined,
              workspaceId,
            ),
        );
      else {
        const path = await resolve();
        if (isCurrent()) onOpenFile(path, target.line, target.column);
      }
    })().catch((reason) => {
      if (isCurrent()) toast.error(userErrorMessage(reason, 'userErrors.files'));
    });
  };
  const openInState = canOpen
    ? resolveFileExplorerOpenInState(
        { kind: 'file', relativePath: target.relativePath ?? '' },
        applications,
        preferred,
        applicationsLoading || Boolean(applicationsError),
      )
    : undefined;
  const openWith = (application: import('@hearth/contracts').AvailableExternalApplication) => {
    if (!workspaceId || !isCurrent()) return;
    void (async () => {
      if (external) {
        const access = await window.hearth.files.external.open(workspaceId, target.path);
        if (!access) return;
        try {
          if (isCurrent())
            await window.hearth.files.external.openWith(access.accessId, application.id);
        } finally {
          await window.hearth.files.external.close(access.accessId);
        }
      } else {
        const path = await resolve();
        if (isCurrent()) await window.hearth.files.openWith(workspaceId, path, application.id);
      }
    })().catch(() => {
      if (isCurrent())
        toast.error(t('fileExplorer.openInFailed', { application: application.label }));
    });
  };
  const copy = (value: string) =>
    void window.hearth.files
      .copyText(value)
      .catch((reason) => toast.error(userErrorMessage(reason, 'userErrors.copy')));
  return (
    <ContextMenu
      open={menuOpen}
      onOpenChange={(open) => {
        setMenuOpen(open);
        if (open) {
          setPathOpen(false);
          if (applications.length === 0) void loadApplications();
        }
      }}
    >
      <Popover open={pathOpen && !menuOpen} onOpenChange={setPathOpen}>
        <PopoverAnchor asChild>
          <ContextMenuTrigger asChild>
            <button
              type="button"
              aria-label={referenceLabel}
              aria-disabled={!canOpen}
              onClick={open}
              onPointerEnter={() => setPathOpen(true)}
              onPointerLeave={() => setPathOpen(false)}
              onFocus={() => setPathOpen(true)}
              onBlur={() => setPathOpen(false)}
              className={cn(
                'markdown-inline-link markdown-file-link not-prose items-baseline border-0 bg-transparent p-0 align-baseline text-[length:var(--ui-font-size)]',
                inlineCode && 'font-mono',
              )}
            >
              {referenceLabel !== undefined ? (
                <ChatFileReferenceLabel
                  path={referenceLabel}
                  directory={target.pathKind === 'directory'}
                />
              ) : (
                <>
                  <FileTypeIcon path={target.path} directory={target.pathKind === 'directory'} />
                  <FileLinkLabelContext.Provider value={true}>
                    <span className="markdown-inline-link-label">{children}</span>
                  </FileLinkLabelContext.Provider>
                </>
              )}
            </button>
          </ContextMenuTrigger>
        </PopoverAnchor>
        <PopoverContent
          side="top"
          onOpenAutoFocus={(event) => event.preventDefault()}
          onCloseAutoFocus={(event) => event.preventDefault()}
          className="pointer-events-none w-[min(24rem,var(--radix-popover-content-available-width))] whitespace-normal font-mono leading-5 [overflow-wrap:anywhere]"
        >
          {fullPath}
          {location}
        </PopoverContent>
      </Popover>
      <ContextMenuContent>
        <ContextMenuGroup>
          <ContextMenuItem disabled={!canOpen} onSelect={open}>
            <HugeiconsIcon icon={File01Icon} aria-hidden="true" />
            {t('chatFileLink.open')}
          </ContextMenuItem>
        </ContextMenuGroup>
        {openInState && <FileOpenInActions state={openInState} onOpen={openWith} />}
        <ContextMenuSeparator />
        <ContextMenuGroup>
          {target.relativePath && (
            <ContextMenuItem onSelect={() => copy(target.relativePath!)}>
              <HugeiconsIcon icon={CopyLinkIcon} aria-hidden="true" />
              {t('chatFileLink.copyRelativePath')}
            </ContextMenuItem>
          )}
          <ContextMenuItem onSelect={() => copy(fullPath)}>
            <HugeiconsIcon icon={CopyLinkIcon} aria-hidden="true" />
            {t('chatFileLink.copyFullPath')}
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}

/** Shared website link behavior for messages and structured tool results. */
export function ExternalMarkdownLink({ href, children }: { href?: string; children: ReactNode }) {
  const { streaming, threadId } = useContext(MarkdownBlockContext);
  const { t } = useTranslation();
  const workspaceId = useAppStore((state) =>
    threadId
      ? state.chatThreads[threadId]?.snapshot?.thread.workspaceId
      : state.workspaceSession?.workspaceId,
  );
  const workspaceAvailable = Boolean(workspaceId);
  const website = browserWebsiteUrl(href);
  const canOpenInApp = Boolean(website && workspaceAvailable);
  const platform = globalThis.window?.hearth?.getPlatform?.() ?? 'linux';
  const openInAppBrowser = () => {
    if (website && workspaceId)
      void navigateWorkspace(workspaceId, () => useAppStore.getState().openBrowserUrl(website));
  };
  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>
        <a
          href={href}
          className="markdown-inline-link markdown-website-link"
          onClick={(event) => {
            event.preventDefault();
            event.stopPropagation();
            if (!href) return;
            if (canOpenInApp && !opensInSystemBrowser(event, platform)) openInAppBrowser();
            else void window.hearth.openExternal(href);
          }}
        >
          {href ? <WebsiteLinkIcon href={href} /> : null}
          <WebsiteLinkLabel href={href} enabled={!streaming}>
            {children}
          </WebsiteLinkLabel>
        </a>
      </ContextMenuTrigger>
      {/* Portal clicks still bubble through React to the enclosing tool disclosure. */}
      <ContextMenuContent onClick={(event) => event.stopPropagation()}>
        <ContextMenuGroup>
          <ContextMenuItem disabled={!canOpenInApp} onSelect={openInAppBrowser}>
            <HugeiconsIcon icon={BrowserIcon} aria-hidden="true" />
            {t('chat.link.openInAppBrowser')}
          </ContextMenuItem>
          <ContextMenuItem
            disabled={!href}
            onSelect={() => href && void window.hearth.openExternal(href)}
          >
            <HugeiconsIcon icon={LinkSquare01Icon} aria-hidden="true" />
            {t('browser.openInSystemBrowser')}
            <ContextMenuShortcut>
              {t('chat.link.modifierClick', { modifier: platform === 'darwin' ? '⌘' : 'Ctrl' })}
            </ContextMenuShortcut>
          </ContextMenuItem>
        </ContextMenuGroup>
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem
            disabled={!href}
            onSelect={() => href && void navigator.clipboard.writeText(href)}
          >
            <HugeiconsIcon icon={Copy01Icon} aria-hidden="true" />
            {t('chat.link.copyLink')}
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}

function MarkdownCodeBlock({
  compact = false,
  code,
  language,
  streaming,
  threadId,
  stateId,
}: {
  compact?: boolean;
  code: string;
  language: string;
  streaming: boolean;
  threadId?: ThreadId;
  stateId?: string;
}) {
  const { t } = useTranslation();
  const [localWrap, setLocalWrap] = useState(false);
  const [wrappedIds, setWrapped] = useChatCodeWrapIds(threadId);
  const [scrollLeftById, setScrollLeft] = useChatCodeScrollLeft(threadId);
  const retainedId = threadId && stateId ? stateId : undefined;
  const wrap = retainedId ? wrappedIds.has(retainedId) : localWrap;
  const setWrap = (value: boolean) => {
    if (retainedId) setWrapped(retainedId, value);
    else setLocalWrap(value);
  };
  const handleScrollLeftChange = useCallback(
    (scrollLeft: number) => {
      if (retainedId) setScrollLeft(retainedId, scrollLeft);
    },
    [retainedId, setScrollLeft],
  );
  const wrapLabel = t(
    wrap ? 'sourceControl.diffToolbar.disableWordWrap' : 'sourceControl.diffToolbar.enableWordWrap',
  );
  return (
    <div className={cn('not-prose my-4', compact && 'my-2 first:mt-0 last:mb-0')}>
      <CodeBlock
        code={code}
        language={agentCodeLanguage(language)}
        status={streaming ? 'streaming' : 'complete'}
        wrap={compact ? false : wrap}
        showHeader={!compact}
        initialScrollLeft={retainedId ? (scrollLeftById?.get(retainedId) ?? 0) : undefined}
        onScrollLeftChange={retainedId ? handleScrollLeftChange : undefined}
        className={
          compact ? 'rounded-xl bg-background/70 [--code-block-padding-x:0.75rem]' : 'rounded-2xl'
        }
        headerActions={
          <Tooltip>
            <TooltipTrigger asChild>
              <Toggle
                size="icon-sm"
                pressed={wrap}
                aria-label={wrapLabel}
                onPressedChange={setWrap}
              >
                <HugeiconsIcon icon={TextWrapIcon} aria-hidden="true" />
              </Toggle>
            </TooltipTrigger>
            <TooltipContent side="top">{wrapLabel}</TooltipContent>
          </Tooltip>
        }
      />
    </div>
  );
}

function agentCodeLanguage(
  language: string,
): 'bash' | 'diff' | 'json' | 'text' | 'tsx' | 'typescript' {
  if (language === 'sh' || language === 'shell') return 'bash';
  if (language === 'ts') return 'typescript';
  if (/^(diff|patch)$/i.test(language)) return 'diff';
  if (language === 'js' || language === 'jsx') return 'tsx';
  if (
    language === 'bash' ||
    language === 'diff' ||
    language === 'json' ||
    language === 'tsx' ||
    language === 'typescript'
  )
    return language;
  return 'text';
}
