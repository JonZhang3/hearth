import { userErrorMessage } from '../../user-error-message';
import { toast } from '@hearth/ui/components/sonner';
import { resolveExternalFilePath } from './external-file-path';
import { openExternalFilePreview, readPreviewBlob } from './file-preview-resource';
import ReactMarkdown, { type ExtraProps } from 'react-markdown';
import rehypeKatex from 'rehype-katex';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize from 'rehype-sanitize';
import remarkBreaks from 'remark-breaks';
import remarkFrontmatter from 'remark-frontmatter';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import 'katex/dist/katex.min.css';
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { ComponentPropsWithoutRef } from 'react';
import type { WorkspaceId } from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';

import { WebsiteLinkIcon } from '../../components/website-link-icon';
import { FileTypeIcon } from '../../components/file-type-icon';
import { useAppStore } from '../../store/app-store';
import {
  getMarkdownImageSnapshot,
  loadMarkdownImage,
  subscribeMarkdownImage,
} from './markdown-image-resource';
import { MermaidViewer } from './mermaid-viewer';
import { StaticCodeBlock } from './static-code-block';
import {
  readFileScrollSessionState,
  writeFileScrollSessionState,
} from './file-viewer-session-state';

interface MarkdownContextValue {
  workspaceId: WorkspaceId;
  relativePath: string;
  externalPath?: string;
}
const MarkdownContext = createContext<MarkdownContextValue | null>(null);

/** Preserves link images when the preview content or scroll state updates. */
function MarkdownPreviewLink({
  href,
  children,
  node,
  ...props
}: ComponentPropsWithoutRef<'a'> & ExtraProps) {
  const context = useContext(MarkdownContext);
  const relativePath = context?.relativePath ?? '';
  const openFile = useAppStore((state) => state.openFile);
  const textLink =
    node?.children.some((child) =>
      child.type === 'text'
        ? child.value.trim().length > 0
        : child.type === 'element' && child.tagName !== 'img',
    ) ?? true;
  const localPath =
    !context?.externalPath &&
    href &&
    !href.startsWith('#') &&
    !/^(?:https?:|data:|blob:)/i.test(href)
      ? resolveRelative(relativePath, href)
      : undefined;
  return (
    <a
      {...props}
      href={href}
      className={cn(props.className, textLink && 'markdown-inline-link')}
      onClick={(event) => {
        if (!href || href.startsWith('#')) return;
        event.preventDefault();
        if (/^https?:/i.test(href)) {
          void window.hearth.openExternal(href);
          return;
        }
        if (context?.externalPath) {
          const path = resolveExternalFilePath(context.externalPath, href);
          if (path)
            void useAppStore
              .getState()
              .openExternalFile(path, undefined, context.workspaceId)
              .catch((reason) => toast.error(userErrorMessage(reason, 'userErrors.files')));
          return;
        }
        const path = resolveRelative(relativePath, href);
        if (path) void openFile(path, path.split('/').at(-1) ?? path);
      }}
    >
      {textLink ? (
        localPath ? (
          <FileTypeIcon path={localPath} />
        ) : (
          <WebsiteLinkIcon href={href ?? ''} />
        )
      ) : null}
      {textLink ? <span className="markdown-inline-link-label">{children}</span> : children}
    </a>
  );
}

function resolveRelative(sourcePath: string, target: string): string | undefined {
  if (/^(?:https?:|data:|blob:)/i.test(target)) return target;
  const cleanTarget = target.split(/[?#]/, 1)[0] ?? '';
  const parts = [
    ...sourcePath.replaceAll('\\', '/').split('/').slice(0, -1),
    ...cleanTarget.split('/'),
  ];
  const normalized: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (normalized.length === 0) return undefined;
      normalized.pop();
    } else normalized.push(part);
  }
  return normalized.join('/');
}

function MarkdownImage({ src, alt, ...props }: ComponentPropsWithoutRef<'img'>) {
  const context = useContext(MarkdownContext);
  const externalSource =
    typeof src === 'string' && /^(?:https?:|data:|blob:)/i.test(src) ? src : undefined;
  const localPath = useMemo(
    () =>
      context && !context.externalPath && typeof src === 'string' && !externalSource
        ? resolveRelative(context.relativePath, src)
        : undefined,
    [context, externalSource, src],
  );
  const subscribe = useCallback(
    (listener: () => void) =>
      context && localPath
        ? subscribeMarkdownImage(context.workspaceId, localPath, listener)
        : () => undefined,
    [context, localPath],
  );
  const getSnapshot = useCallback(
    () =>
      externalSource ??
      (context && localPath ? getMarkdownImageSnapshot(context.workspaceId, localPath) : undefined),
    [context, externalSource, localPath],
  );
  const resolved = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
  useEffect(() => {
    if (context && localPath) void loadMarkdownImage(context.workspaceId, localPath);
  }, [context, localPath]);
  const [externalImage, setExternalImage] = useState<string>();
  useEffect(() => {
    const path =
      context?.externalPath && typeof src === 'string' && !externalSource
        ? resolveExternalFilePath(context.externalPath, src)
        : undefined;
    if (!context || !path) return;
    const owner = context.workspaceId;
    let active = true;
    let url: string | undefined;
    setExternalImage(undefined);
    void (async () => {
      const access = await window.hearth.files.external.open(owner, path);
      if (!access) return;
      try {
        if (
          !active ||
          access.result.kind !== 'binary-preview' ||
          !access.result.mimeType.startsWith('image/')
        )
          return;
        const blob = await readPreviewBlob(await openExternalFilePreview(access.accessId));
        if (!active) return;
        url = URL.createObjectURL(blob);
        setExternalImage(url);
      } finally {
        await window.hearth.files.external.close(access.accessId).catch(() => undefined);
      }
    })().catch(() => undefined);
    return () => {
      active = false;
      if (url) URL.revokeObjectURL(url);
    };
  }, [context, externalSource, src]);
  return <img {...props} src={externalImage ?? resolved} alt={alt ?? ''} />;
}

/** Renders sanitized Workspace Markdown with controlled local file and external link routing. */
export function MarkdownPreview({
  workspaceId,
  relativePath,
  content,
  stateKey,
  externalPath,
}: MarkdownContextValue & { content: string; stateKey?: string }) {
  const context = useMemo(
    () => ({ workspaceId, relativePath, externalPath }),
    [relativePath, workspaceId, externalPath],
  );
  const scrollRef = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    if (!stateKey) return undefined;
    const restored = readFileScrollSessionState(stateKey);
    if (restored) scrollRef.current?.scrollTo(restored);
    return () =>
      writeFileScrollSessionState(stateKey, {
        left: scrollRef.current?.scrollLeft ?? 0,
        top: scrollRef.current?.scrollTop ?? 0,
      });
  }, [stateKey]);
  return (
    <MarkdownContext.Provider value={context}>
      <article
        ref={scrollRef}
        className="app-scrollbar markdown-preview file-scroll-surface prose prose-sm h-full w-full max-w-none overflow-auto bg-background p-6 text-foreground"
      >
        <ReactMarkdown
          remarkPlugins={[remarkGfm, remarkBreaks, remarkFrontmatter, remarkMath]}
          rehypePlugins={[rehypeRaw, rehypeSanitize, rehypeKatex]}
          components={{
            img: MarkdownImage,
            a: MarkdownPreviewLink,
            code: ({ className, children, ...props }) =>
              className === 'language-mermaid' ? (
                <MermaidViewer content={String(children).trimEnd()} />
              ) : className?.startsWith('language-') ? (
                <StaticCodeBlock
                  code={String(children).replace(/\n$/, '')}
                  language={className.slice('language-'.length)}
                  className={className}
                />
              ) : (
                <code {...props} className={cn('markdown-inline-code', className)}>
                  {children}
                </code>
              ),
          }}
        >
          {content}
        </ReactMarkdown>
      </article>
    </MarkdownContext.Provider>
  );
}
