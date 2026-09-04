import { useState, type ReactNode } from 'react';
import ReactMarkdown, { defaultUrlTransform } from 'react-markdown';
import rehypeKatex from 'rehype-katex';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize, { defaultSchema } from 'rehype-sanitize';
import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';

import { CodeBlock } from '@hearth/ui/components/agents/code-block';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuTrigger } from '@hearth/ui/components/context-menu';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';

import { FileTypeIcon, fileNameForLanguage } from '../../components/file-type-icon';
import { resolveChatFileLink, type ChatFileLink } from './chat-file-links';

interface ChatMarkdownProps {
  content: string;
  streaming: boolean;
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
export function ChatMarkdown({ content, streaming, workspacePath, onOpenFile }: ChatMarkdownProps) {
  return <div className="markdown-preview prose prose-sm max-w-none break-words text-foreground dark:prose-invert prose-pre:bg-transparent prose-pre:p-0">
    <ReactMarkdown
      urlTransform={(url) => url.startsWith('file:') ? url : defaultUrlTransform(url)}
      remarkPlugins={[remarkGfm, remarkBreaks, remarkMath]}
      rehypePlugins={[rehypeRaw, [rehypeSanitize, CHAT_MARKDOWN_SANITIZE_SCHEMA], rehypeKatex]}
      components={{
        a: ({ href, children }) => {
          const target = href && workspacePath ? resolveChatFileLink(href, workspacePath) : undefined;
          return target
            ? <MarkdownFileTag target={target} onOpenFile={onOpenFile}>{children}</MarkdownFileTag>
            : <ExternalMarkdownLink href={href}>{children}</ExternalMarkdownLink>;
        },
        pre: ({ children }) => <>{children}</>,
        code: ({ className, children }) => {
          const language = /language-([\w-]+)/.exec(className ?? '')?.[1];
          const value = plainText(children).replace(/\n$/, '');
          if (language) return <MarkdownCodeBlock code={value} language={language} streaming={streaming} />;
          const target = workspacePath ? resolveChatFileLink(value, workspacePath) : undefined;
          return target
            ? <MarkdownFileTag target={target} onOpenFile={onOpenFile}>{children}</MarkdownFileTag>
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

/** Extracts Markdown text without serializing React element objects. */
function plainText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(plainText).join('');
  if (node && typeof node === 'object' && 'props' in node) {
    return plainText((node as { props: { children?: ReactNode } }).props.children);
  }
  return '';
}

function MarkdownFileTag({ target, onOpenFile, children }: {
  target: ChatFileLink;
  onOpenFile: ChatMarkdownProps['onOpenFile'];
  children: ReactNode;
}) {
  const label = plainText(children).trim() || target.path.split('/').at(-1) || target.path;
  const location = target.line ? `L${target.line}${target.column ? `:C${target.column}` : ''}` : undefined;
  const open = () => {
    if (target.relativePath) onOpenFile(target.relativePath, target.line, target.column);
  };
  return <Tooltip>
    <ContextMenu>
      <TooltipTrigger asChild>
        <ContextMenuTrigger asChild>
          <button type="button" disabled={!target.openable} onClick={open} className={cn(
            'not-prose inline-flex max-w-full items-center gap-1 rounded-md bg-muted/80 px-1.5 py-0.5 align-baseline font-mono text-[length:var(--ui-font-size)] text-foreground/85',
            target.openable && 'cursor-pointer hover:bg-accent',
          )}>
            <FileTypeIcon path={target.path} className="size-3.5" />
            <span className="truncate">{label}</span>
            {location ? <span className="shrink-0 text-muted-foreground">{location}</span> : null}
          </button>
        </ContextMenuTrigger>
      </TooltipTrigger>
      <ContextMenuContent>
        <ContextMenuItem disabled={!target.openable} onSelect={open}>Open file</ContextMenuItem>
        {target.relativePath ? <ContextMenuItem onSelect={() => void navigator.clipboard.writeText(target.relativePath!)}>Copy relative path</ContextMenuItem> : null}
        <ContextMenuItem onSelect={() => void navigator.clipboard.writeText(target.path)}>Copy full path</ContextMenuItem>
      </ContextMenuContent>
    </ContextMenu>
    <TooltipContent className="max-w-[min(40rem,calc(100vw-2rem))] font-mono">{target.path}</TooltipContent>
  </Tooltip>;
}

function ExternalMarkdownLink({ href, children }: { href?: string; children: ReactNode }) {
  return <ContextMenu>
    <ContextMenuTrigger asChild>
      <a href={href} onClick={(event) => {
        event.preventDefault();
        if (href) void window.hearth.openExternal(href);
      }}>{children}</a>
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
