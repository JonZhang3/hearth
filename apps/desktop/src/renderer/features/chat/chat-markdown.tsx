import { useEffect, useMemo, useState, type ReactNode } from 'react';
import ReactMarkdown, { defaultUrlTransform } from 'react-markdown';
import rehypeKatex from 'rehype-katex';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize, { defaultSchema } from 'rehype-sanitize';
import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import { LinkSquare01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';

import { CodeBlock } from '@hearth/ui/components/agents/code-block';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from '@hearth/ui/components/context-menu';
import { Popover, PopoverAnchor, PopoverContent } from '@hearth/ui/components/popover';
import { cn } from '@hearth/ui/lib/utils';
import type { WorkspaceId } from '@hearth/contracts';

import { FileTypeIcon, fileNameForLanguage } from '../../components/file-type-icon';
import { buildChatFileParentSuffixes, confirmChatFileLink, extractChatFileLinks, resolveChatFileLink, type ChatFileLink } from './chat-file-links';

interface ChatMarkdownProps {
  content: string;
  streaming: boolean;
  workspaceId?: WorkspaceId;
  workspacePath?: string;
  onOpenFile: (relativePath: string, line?: number, column?: number) => void;
}

const CHAT_MARKDOWN_SANITIZE_SCHEMA = {
  ...defaultSchema,
  protocols: {
    ...defaultSchema.protocols,
    href: [...(defaultSchema.protocols?.href ?? []), 'file'],
  },
};

/** Renders safe Chat Markdown with Workspace-aware file navigation. */
export function ChatMarkdown({ content, streaming, workspaceId, workspacePath, onOpenFile }: ChatMarkdownProps) {
  const parsedFileLinks = useMemo(
    () => workspacePath && !streaming ? extractChatFileLinks(content, workspacePath) : [],
    [content, streaming, workspacePath],
  );
  const requestedPaths = useMemo(
    () => [...new Set(parsedFileLinks.flatMap((target) => target.relativePath ? [target.relativePath] : []))].slice(0, 100),
    [parsedFileLinks],
  );
  const [resolvedPaths, setResolvedPaths] = useState<Map<string, string | null>>(() => new Map());

  useEffect(() => {
    if (streaming || !workspaceId || requestedPaths.length === 0) return;
    let active = true;
    void window.hearth.files.resolveReferences(workspaceId, requestedPaths).then((resolutions) => {
      if (!active) return;
      setResolvedPaths(new Map(resolutions.map(({ requestedPath, resolvedPath }) => [requestedPath, resolvedPath])));
    }).catch(() => {
      if (active) setResolvedPaths(new Map(requestedPaths.map((path) => [path, null])));
    });
    return () => { active = false; };
  }, [requestedPaths, streaming, workspaceId]);

  const renderedFileLinks = useMemo(
    () => parsedFileLinks.map((target) => materializeChatFileLink(target, resolvedPaths, workspacePath)),
    [parsedFileLinks, resolvedPaths, workspacePath],
  );
  const parentSuffixes = useMemo(
    () => buildChatFileParentSuffixes(renderedFileLinks.map(({ path }) => path)),
    [renderedFileLinks],
  );
  const fileTag = (target: ChatFileLink, children: ReactNode) => {
    const renderedTarget = materializeChatFileLink(target, resolvedPaths, workspacePath);
    return <MarkdownFileTag
      target={renderedTarget}
      parentSuffix={parentSuffixes.get(renderedTarget.path.replaceAll('\\', '/'))}
      onOpenFile={onOpenFile}
    >{children}</MarkdownFileTag>;
  };

  return <div className="markdown-preview prose prose-sm max-w-none break-words text-foreground dark:prose-invert prose-pre:bg-transparent prose-pre:p-0">
    <ReactMarkdown
      urlTransform={(url) => url.startsWith('file:') ? url : defaultUrlTransform(url)}
      remarkPlugins={[remarkGfm, remarkBreaks, remarkMath]}
      rehypePlugins={[rehypeRaw, [rehypeSanitize, CHAT_MARKDOWN_SANITIZE_SCHEMA], rehypeKatex]}
      components={{
        a: ({ href, children }) => {
          const target = href && workspacePath ? resolveChatFileLink(href, workspacePath) : undefined;
          return target
            ? fileTag(target, children)
            : <ExternalMarkdownLink href={href}>{children}</ExternalMarkdownLink>;
        },
        pre: ({ children }) => <>{children}</>,
        code: ({ className, children }) => {
          const language = /language-([\w-]+)/.exec(className ?? '')?.[1];
          const value = plainText(children).replace(/\n$/, '');
          if (language) return <MarkdownCodeBlock code={value} language={language} streaming={streaming} />;
          const target = workspacePath ? resolveChatFileLink(value, workspacePath) : undefined;
          return target
            ? fileTag(target, children)
            : <code className={cn('markdown-inline-code', className)}>{children}</code>;
        },
        table: ({ children }) => <div className="app-scrollbar my-4 overflow-x-auto"><table>{children}</table></div>,
        details: ({ children, ...props }) => <details {...props} className="group my-3 rounded-lg border border-border/70 px-3 open:pb-3">{children}</details>,
        summary: ({ children, ...props }) => <summary {...props} className="cursor-pointer select-none py-2 font-medium marker:text-muted-foreground">{children}</summary>,
        input: ({ type, ...props }) => type === 'checkbox'
          ? <input {...props} type="checkbox" disabled aria-readonly="true" />
          : <input {...props} type={type} />,
      }}
    >{content}</ReactMarkdown>
  </div>;
}

/** Uses only Runtime-confirmed paths as openable file targets. */
function materializeChatFileLink(
  target: ChatFileLink,
  resolvedPaths: ReadonlyMap<string, string | null>,
  workspacePath?: string,
): ChatFileLink {
  if (!target.relativePath || !workspacePath) return target;
  const resolvedPath = resolvedPaths.get(target.relativePath);
  if (!resolvedPath) return { ...target, path: target.sourcePath, openable: false };
  return confirmChatFileLink(target, resolvedPath, workspacePath);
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

function MarkdownFileTag({ target, parentSuffix, onOpenFile, children }: {
  target: ChatFileLink;
  parentSuffix?: string;
  onOpenFile: ChatMarkdownProps['onOpenFile'];
  children: ReactNode;
}) {
  const [pathOpen, setPathOpen] = useState(false);
  const normalizedPath = target.path.replaceAll('\\', '/');
  const basename = normalizedPath.split('/').at(-1) || plainText(children).trim() || target.path;
  const location = target.line ? `L${target.line}${target.column ? `:C${target.column}` : ''}` : undefined;
  const displayPath = parentSuffix ? `${parentSuffix}/${basename}` : basename;
  const label = [displayPath, location].filter(Boolean).join(' · ');
  const open = () => {
    if (target.openable && target.relativePath) onOpenFile(target.relativePath, target.line, target.column);
  };
  return <ContextMenu>
    <Popover open={pathOpen} onOpenChange={setPathOpen}>
      <PopoverAnchor asChild>
        <ContextMenuTrigger asChild>
          <button type="button" disabled={!target.openable} onClick={open} onPointerEnter={() => setPathOpen(true)} onPointerLeave={() => setPathOpen(false)} onFocus={() => setPathOpen(true)} onBlur={() => setPathOpen(false)} className="markdown-inline-link not-prose border-0 bg-transparent p-0 align-baseline font-mono text-[length:var(--ui-font-size)]">
            <FileTypeIcon path={target.path} />
            <span className="markdown-inline-link-label">{label}</span>
          </button>
        </ContextMenuTrigger>
      </PopoverAnchor>
      <PopoverContent side="top" onOpenAutoFocus={(event) => event.preventDefault()} onCloseAutoFocus={(event) => event.preventDefault()} className="pointer-events-none w-[min(24rem,var(--radix-popover-content-available-width))] whitespace-normal font-mono leading-5 [overflow-wrap:anywhere]">
        {target.path}
      </PopoverContent>
    </Popover>
    <ContextMenuContent>
      <ContextMenuItem disabled={!target.openable} onSelect={open}>Open file</ContextMenuItem>
      {target.relativePath ? <ContextMenuItem onSelect={() => void navigator.clipboard.writeText(target.relativePath!)}>Copy relative path</ContextMenuItem> : null}
      <ContextMenuItem onSelect={() => void navigator.clipboard.writeText(target.path)}>Copy full path</ContextMenuItem>
    </ContextMenuContent>
  </ContextMenu>;
}

function ExternalMarkdownLink({ href, children }: { href?: string; children: ReactNode }) {
  return <ContextMenu>
    <ContextMenuTrigger asChild>
      <a href={href} className="markdown-inline-link" onClick={(event) => {
        event.preventDefault();
        if (href) void window.hearth.openExternal(href);
      }}>
        {href ? <HugeiconsIcon icon={LinkSquare01Icon} aria-hidden="true" /> : null}
        <span className="markdown-inline-link-label">{children}</span>
      </a>
    </ContextMenuTrigger>
    <ContextMenuContent>
      <ContextMenuItem disabled={!href} onSelect={() => href && void window.hearth.openExternal(href)}>Open link</ContextMenuItem>
      <ContextMenuItem disabled={!href} onSelect={() => href && void navigator.clipboard.writeText(href)}>Copy link</ContextMenuItem>
    </ContextMenuContent>
  </ContextMenu>;
}

function MarkdownCodeBlock({ code, language, streaming }: { code: string; language: string; streaming: boolean }) {
  const [wrap, setWrap] = useState(false);
  const fileName = fileNameForLanguage(language);
  return <div className="not-prose relative">
    <CodeBlock
      code={code}
      language={agentCodeLanguage(language)}
      filename={<FileTypeIcon path={fileName} className="size-3.5" />}
      status={streaming ? 'streaming' : 'complete'}
      showLineNumbers={code.includes('\n')}
      wrap={wrap}
      className="rounded-lg"
    />
    <button type="button" aria-pressed={wrap} onClick={() => setWrap((value) => !value)} className="absolute right-11 top-1.5 z-10 rounded-md px-2 py-1 text-xs text-muted-foreground hover:bg-background/70 hover:text-foreground">
      {wrap ? 'No wrap' : 'Wrap'}
    </button>
  </div>;
}

function agentCodeLanguage(language: string): 'bash' | 'diff' | 'json' | 'text' | 'tsx' | 'typescript' {
  if (language === 'sh' || language === 'shell') return 'bash';
  if (language === 'ts') return 'typescript';
  if (language === 'js' || language === 'jsx') return 'tsx';
  if (language === 'bash' || language === 'diff' || language === 'json' || language === 'tsx' || language === 'typescript') return language;
  return 'text';
}
