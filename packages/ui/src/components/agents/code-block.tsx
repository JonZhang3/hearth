'use client';
// beui.dev/components/agents/code-block

import { Check, Copy, LoaderCircle, SourceCode } from '@hearth/ui/components/agents/hugeicons';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useReducedMotion } from 'motion/react';
import {
  type ReactNode,
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  type AgentCodeLanguage,
  type AgentCodeTokenLines,
  AgentCodeLine,
  useAgentCodeTokens,
} from '@hearth/ui/components/agents/agent-code';
import { cn } from '@hearth/ui/lib/utils';

const EMPTY_HIGHLIGHT_LINES: number[] = [];

export type CodeBlockStatus = 'streaming' | 'complete';

export interface CodeBlockProps {
  code: string;
  language?: AgentCodeLanguage;
  filename?: ReactNode;
  status?: CodeBlockStatus;
  highlightLines?: number[];
  wrap?: boolean;
  initialScrollLeft?: number;
  onScrollLeftChange?: (scrollLeft: number) => void;
  copyable?: boolean;
  onCopy?: () => void | Promise<void>;
  /** Hides the entire toolbar for compact embedded code surfaces. */
  showHeader?: boolean;
  headerActions?: ReactNode;
  className?: string;
}

export function CodeBlock({
  code,
  language = 'typescript',
  filename,
  status = 'complete',
  highlightLines = EMPTY_HIGHLIGHT_LINES,
  wrap = false,
  initialScrollLeft,
  onScrollLeftChange,
  copyable = true,
  onCopy,
  showHeader = true,
  headerActions,
  className,
}: CodeBlockProps) {
  const reduce = useReducedMotion() ?? false;
  const viewportRef = useRef<HTMLDivElement>(null);
  const copyTimer = useRef<number | undefined>(undefined);
  const [copied, setCopied] = useState(false);
  const streaming = status === 'streaming';
  // Streaming prefixes are short-lived; retain the last valid prefix and highlight once settled.
  const tokens = useAgentCodeTokens(code, language, !streaming);
  const highlighted = useMemo(() => new Set(highlightLines), [highlightLines]);
  const lines = useMemo(() => {
    let offset = 0;
    return code.split('\n').map((content) => {
      const line = { content, offset };
      offset += content.length + 1;
      return line;
    });
  }, [code]);

  useEffect(
    () => () => {
      if (copyTimer.current) window.clearTimeout(copyTimer.current);
    },
    [],
  );

  useLayoutEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport || initialScrollLeft === undefined) return;
    const target = wrap ? 0 : initialScrollLeft;
    viewport.scrollLeft = target;
    const frame = requestAnimationFrame(() => {
      viewport.scrollLeft = target;
    });
    return () => cancelAnimationFrame(frame);
  }, [initialScrollLeft, wrap]);

  useLayoutEffect(() => {
    if (!wrap) return;
    onScrollLeftChange?.(0);
  }, [onScrollLeftChange, wrap]);

  const handleCopy = useCallback(async () => {
    setCopied(false);
    if (copyTimer.current) window.clearTimeout(copyTimer.current);
    try {
      if (onCopy) await onCopy();
      else await navigator.clipboard.writeText(code);
      setCopied(true);
      copyTimer.current = window.setTimeout(() => setCopied(false), 1600);
    } catch {
      // Failed clipboard writes must not show success.
    }
  }, [code, onCopy]);

  return (
    <div
      data-slot="code-block"
      data-state={status}
      aria-busy={streaming}
      className={cn(
        'w-full overflow-hidden rounded-2xl bg-muted/65 text-[length:var(--ui-font-size)]',
        className,
      )}
    >
      {showHeader ? (
        <div className="flex h-12 items-center gap-2.5 px-5">
          <SourceCode aria-hidden="true" className="size-4 shrink-0 text-foreground/85" />
          {filename ? (
            <span className="min-w-0 truncate font-mono text-[length:var(--ui-font-size)] text-foreground/80">
              {filename}
            </span>
          ) : null}
          <span className="text-[length:var(--ui-font-size)] font-medium text-foreground/85">
            {languageLabel(language)}
          </span>
          <span className="ml-auto" />
          {streaming ? (
            <span className="inline-flex shrink-0 items-center gap-1 text-[length:var(--ui-font-size)] font-medium text-blue-600 dark:text-blue-400">
              <LoaderCircle className={cn('size-3', !reduce && 'animate-spin')} />
              Writing
            </span>
          ) : null}
          {headerActions}
          {copyable || onCopy ? (
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={copied ? 'Copied' : 'Copy code'}
                  onClick={handleCopy}
                  className="hover:bg-background/70 hover:text-foreground"
                >
                  {copied ? (
                    <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                  ) : (
                    <Copy className="size-3.5" />
                  )}
                </Button>
              </TooltipTrigger>
              <TooltipContent side="top">{copied ? 'Copied' : 'Copy code'}</TooltipContent>
            </Tooltip>
          ) : null}
        </div>
      ) : null}

      <div
        ref={viewportRef}
        role={streaming ? 'log' : undefined}
        aria-live={streaming ? 'polite' : undefined}
        className={cn(
          'scrollbar-hide overflow-x-auto overflow-y-visible',
          showHeader ? 'pb-5 pt-2' : 'py-2',
        )}
        onScroll={(event) => onScrollLeftChange?.(event.currentTarget.scrollLeft)}
      >
        <pre
          className={cn(
            'code-font-size !m-0 !rounded-none !bg-transparent !p-0 font-mono text-foreground/85',
            wrap ? 'w-full min-w-0' : 'min-w-max',
          )}
        >
          <code className="!rounded-none !bg-transparent !p-0 !text-[length:inherit]">
            {Array.from({ length: Math.ceil(lines.length / 64) }, (_, index) => (
              <CodeLineChunk
                key={index}
                lines={lines}
                start={index * 64}
                tokens={tokens}
                wrap={wrap}
                highlighted={highlighted}
              />
            ))}
          </code>
        </pre>
      </div>
    </div>
  );
}

/** Returns the product-facing label for a syntax language identifier. */
function languageLabel(language: AgentCodeLanguage): string {
  if (language === 'typescript') return 'TypeScript';
  if (language === 'tsx') return 'TSX';
  if (language === 'json') return 'JSON';
  if (language === 'markdown') return 'Markdown';
  if (language === 'bash') return 'Shell';
  if (language === 'diff') return 'Diff';
  return 'Plain Text';
}

interface CodeLineChunkProps {
  lines: Array<{ content: string; offset: number }>;
  start: number;
  tokens: AgentCodeTokenLines | null;
  wrap: boolean;
  highlighted: ReadonlySet<number>;
}

/** Stable chunks keep each token batch from recreating thousands of already painted line nodes. */
const CodeLineChunk = memo(
  function CodeLineChunk({ lines, start, tokens, wrap, highlighted }: CodeLineChunkProps) {
    return (
      <>
        {lines.slice(start, start + 64).map((line, index) => (
          <span
            key={line.offset}
            className={cn(
              'block min-h-5 px-[var(--code-block-padding-x,1.25rem)]',
              highlighted.has(start + index + 1) && 'bg-blue-500/[0.07]',
            )}
          >
            <AgentCodeLine
              code={line.content}
              tokens={tokens?.[start + index]}
              className={cn(wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre')}
            />
          </span>
        ))}
      </>
    );
  },
  (previous, next) =>
    previous.lines === next.lines &&
    previous.start === next.start &&
    previous.wrap === next.wrap &&
    previous.highlighted === next.highlighted &&
    previous.lines
      .slice(previous.start, previous.start + 64)
      .every(
        (_, index) =>
          previous.tokens?.[previous.start + index] === next.tokens?.[next.start + index],
      ),
);
