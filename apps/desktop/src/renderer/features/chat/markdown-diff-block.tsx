import { useLayoutEffect, useRef, useState } from 'react';
import type { ThreadId } from '@hearth/contracts';
import { useChatCodeScrollLeft, useChatCodeWrapIds } from './chat-disclosure';
import { Toggle } from '@hearth/ui/components/toggle';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { TextWrapIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useTranslation } from 'react-i18next';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import { cn } from '@hearth/ui/lib/utils';

/** Streaming snippets need no complete patch header; preserve every source character. */
export function MarkdownDiffBlock({
  code,
  threadId,
  stateId,
}: {
  code: string;
  threadId?: ThreadId;
  stateId?: string;
}) {
  const { t } = useTranslation();
  const [localWrap, setLocalWrap] = useState(false);
  const [wrappedIds, setWrapped] = useChatCodeWrapIds(threadId);
  const [scrollPositions, setScrollLeft] = useChatCodeScrollLeft(threadId);
  const retainedId = threadId && stateId ? stateId : undefined;
  const wrap = retainedId ? wrappedIds.has(retainedId) : localWrap;
  const setWrap = (value: boolean) => {
    if (retainedId) setWrapped(retainedId, value);
    else setLocalWrap(value);
  };
  const viewport = useRef<HTMLPreElement>(null);
  useLayoutEffect(() => {
    if (viewport.current && retainedId)
      viewport.current.scrollLeft = wrap ? 0 : (scrollPositions?.get(retainedId) ?? 0);
  }, [retainedId, scrollPositions, wrap]);
  const wrapLabel = t(
    wrap ? 'sourceControl.diffToolbar.disableWordWrap' : 'sourceControl.diffToolbar.enableWordWrap',
  );
  return (
    <div className="not-prose overflow-hidden rounded-lg border">
      <header className="flex items-center justify-between border-b px-3 py-1 text-sm">
        <span>diff</span>
        <div className="flex items-center gap-1">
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
          <CopyFeedbackButton
            variant="ghost"
            size="icon-sm"
            aria-label={t('chatResponse.copy')}
            onCopy={() => window.hearth.clipboard.writeText(code)}
          />
        </div>
      </header>
      <pre
        ref={viewport}
        onScroll={(event) => {
          if (retainedId && !wrap) setScrollLeft(retainedId, event.currentTarget.scrollLeft);
        }}
        className={cn(
          'app-scrollbar code-font-size m-0 overflow-auto font-mono',
          wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre',
        )}
      >
        <code>
          {code.split('\n').map((line, index, lines) => {
            const metadata = /^(---|\+\+\+|diff |index |@@)/.test(line);
            return (
              <span
                key={index}
                className={cn(
                  'block min-h-[1lh] px-3',
                  !metadata && line.startsWith('+') && 'bg-emerald-500/10',
                  !metadata && line.startsWith('-') && 'bg-destructive/10',
                  metadata && 'text-muted-foreground',
                )}
              >
                {line}
                {index < lines.length - 1 ? '\n' : ''}
              </span>
            );
          })}
        </code>
      </pre>
    </div>
  );
}
