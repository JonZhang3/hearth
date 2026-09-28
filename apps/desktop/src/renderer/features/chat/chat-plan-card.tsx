import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type MouseEvent as ReactMouseEvent,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useReducedMotion } from 'motion/react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  Copy01Icon,
  Download01Icon,
  EllipsisIcon,
  FolderDownloadIcon,
} from '@hugeicons/core-free-icons';
import type { ChatActivity, ChatMessage, WorkspaceId } from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { CollapsibleHeightPanel } from '@hearth/ui/components/agents/collapsible-height-panel';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { Input } from '@hearth/ui/components/input';
import { useCollapsibleHeight } from '@hearth/ui/hooks/use-collapsible-height';
import { EASE_OUT } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';
import { useChatDisclosureIds } from './chat-disclosure';
import {
  CHAT_DISCLOSURE_ENTER_DURATION_MS,
  CHAT_DISCLOSURE_EXIT_DURATION_MS,
} from './chat-disclosure-motion';
import { ChatMarkdown } from './chat-markdown';

const PLAN_HEADING_PATTERN = /^\s{0,3}#{1,6}\s+(.+)$/m;

/** Bounds the collapsed Plan window so a long document previews without dominating the Timeline. */
const PLAN_COLLAPSED_HEIGHT = 416;

/** Bounds the preview without consulting the element, so the reference stays stable. */
const clampPlanPreview = () => PLAN_COLLAPSED_HEIGHT;

/** Returns the first Markdown heading as the concise Plan title. */
export function chatPlanTitle(content: string): string | undefined {
  return PLAN_HEADING_PATTERN.exec(content)?.[1]?.trim();
}

/** Removes the heading promoted into the card header without changing the remaining Markdown. */
export function chatPlanBody(content: string): string {
  const match = PLAN_HEADING_PATTERN.exec(content);
  if (!match) return content.trim();
  return [
    content.slice(0, match.index).trimEnd(),
    content.slice(match.index + match[0].length).trimStart(),
  ]
    .filter(Boolean)
    .join('\n\n');
}

/** Reports whether a Plan is long enough that previewing it serves the reader better than showing it whole. */
export function chatPlanIsLong(body: string): boolean {
  return body.length > 900 || body.split('\n').length > 20;
}

export interface ChatPlanStreamingState {
  /** Holds the Plan open for the duration of one streamed write. */
  open: boolean;
  streaming: boolean;
}

/** Keeps a Plan open while the Provider writes it and closes it once, when the write settles.
 *
 * Only an observed transition closes the Plan, so a Plan that was already complete when its row
 * mounted — restored history, or a Provider that emits the document in a single event — lands
 * collapsed instead of animating shut. Reacting to edges rather than to the current status also
 * survives the virtualizer unmounting and remounting the row mid-stream. */
export function chatPlanStreamingStep(
  state: ChatPlanStreamingState,
  streaming: boolean,
): ChatPlanStreamingState {
  if (streaming === state.streaming) return state;
  return { open: streaming, streaming };
}

/** Closes a Plan the reader collapsed themselves, without disturbing whether it is still streaming. */
export function chatPlanStreamingClose(state: ChatPlanStreamingState): ChatPlanStreamingState {
  return state.open ? { ...state, open: false } : state;
}

/** Builds a portable filename from the Plan title and falls back to a stable default. */
export function chatPlanFilename(content: string): string {
  const title = chatPlanTitle(content)
    ?.normalize('NFKC')
    .replace(/[\\/:*?"<>|\u0000-\u001f]/g, '-')
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '')
    .slice(0, 80);
  return `${title || 'plan'}.md`;
}

/** Presents a Plan as a dedicated document with progressive disclosure and safe export actions. */
export function ChatPlanCard({
  message,
  content,
  workspaceId,
  workspacePath,
  onOpenFile,
  onExpandedChange,
  onStreamingSettled,
}: {
  message: ChatMessage | ChatActivity;
  content: string;
  workspaceId: WorkspaceId;
  workspacePath?: string;
  onOpenFile(relativePath: string, line?: number, column?: number): void;
  onExpandedChange?(expanded: boolean, anchor: HTMLElement): void;
  onStreamingSettled?(anchor: HTMLElement): void;
}) {
  const { t } = useTranslation();
  const reduce = useReducedMotion() ?? false;
  const contentId = useId();
  const [expandedIds, updateExpanded] = useChatDisclosureIds(message.threadId);
  const expanded = expandedIds.has(message.id);
  const rootRef = useRef<HTMLElement>(null);
  const headerSentinelRef = useRef<HTMLDivElement>(null);
  const [headerStuck, setHeaderStuck] = useState(false);
  /** Delegates disclosure changes to the Timeline so the Plan header remains visually anchored. */
  const setExpanded = (open: boolean) => {
    if (onExpandedChange && rootRef.current) onExpandedChange(open, rootRef.current);
    else
      updateExpanded((ids) => {
        const next = new Set(ids);
        if (open) next.add(message.id);
        else next.delete(message.id);
        return next;
      });
  };
  const filename = chatPlanFilename(content);
  const [saving, setSaving] = useState(false);
  const [actionsOpen, setActionsOpen] = useState(false);
  const [path, setPath] = useState(filename);
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState('');
  const complete = message.status === 'done' && !('interrupted' in message && message.interrupted);
  const body = chatPlanBody(content);
  // Messages report 'streaming'; the Activity projection of a Plan reports 'running'.
  const streaming = message.status === 'streaming' || message.status === 'running';
  const [streamingState, setStreamingState] = useState<ChatPlanStreamingState>(() => ({
    open: streaming,
    streaming,
  }));
  const open = expanded || streamingState.open;
  // `streaming` short-circuits first: `chatPlanIsLong` splits the body into lines on every
  // streamed token otherwise, when its result is already going to be discarded.
  const long = streaming || chatPlanIsLong(body);
  const { contentRef, fullHeight, collapsedHeight, isFirstSettle } =
    useCollapsibleHeight<HTMLDivElement>(clampPlanPreview);

  useLayoutEffect(() => {
    const next = chatPlanStreamingStep(streamingState, streaming);
    if (next === streamingState) return;
    const settled = streamingState.open && !next.open;
    setStreamingState(next);
    // Reported before the collapse commits, so the Timeline can read the pre-collapse geometry.
    if (settled && !expanded && rootRef.current) onStreamingSettled?.(rootRef.current);
  }, [expanded, onStreamingSettled, streaming, streamingState]);

  /** Reports when the header has left its resting place, so it only grows a surface once it is
   * actually floating over the document rather than sitting flush inside the card. */
  useEffect(() => {
    const sentinel = headerSentinelRef.current;
    const viewport = rootRef.current?.closest('[data-chat-viewport]');
    if (!sentinel || !viewport || typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(
      ([entry]) => setHeaderStuck(entry ? !entry.isIntersecting : false),
      { root: viewport },
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, []);

  /** Closes the streamed disclosure alongside the reader's own choice so one click always reads. */
  const toggle = () => {
    if (open && streamingState.open) setStreamingState(chatPlanStreamingClose(streamingState));
    setExpanded(!open);
  };

  const clamped = long && !open;
  const previewHeight = clamped ? collapsedHeight : null;
  const showFade =
    clamped && fullHeight !== null && collapsedHeight !== null && fullHeight > collapsedHeight + 1;

  /** Reports export failures locally without changing conversation state. */
  const perform = async (action: () => Promise<unknown>) => {
    setBusy(true);
    setFeedback('');
    try {
      await action();
    } catch (error) {
      setFeedback(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  };

  /** Downloads the complete Plan with a title-derived filename. */
  const download = () => {
    const url = URL.createObjectURL(
      new Blob([`${content.trimEnd()}\n`], { type: 'text/markdown;charset=utf-8' }),
    );
    const link = document.createElement('a');
    link.href = url;
    link.download = filename;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1_000);
  };

  /** Opens the shared Context Menu below the actions button on ordinary click. */
  const toggleActions = (event: ReactMouseEvent<HTMLButtonElement>) => {
    if (actionsOpen) {
      setActionsOpen(false);
      return;
    }
    const rect = event.currentTarget.getBoundingClientRect();
    event.currentTarget.dispatchEvent(
      new MouseEvent('contextmenu', {
        bubbles: true,
        cancelable: true,
        clientX: rect.right - 4,
        clientY: rect.bottom + 4,
      }),
    );
  };

  return (
    <section
      ref={rootRef}
      data-chat-plan
      className="rounded-[24px] border border-border/80 bg-card/70 p-4 sm:p-5"
    >
      <div ref={headerSentinelRef} aria-hidden="true" />
      <div
        data-stuck={headerStuck ? '' : undefined}
        // Pulled out to the card's edges so the surface it grows while floating covers the document
        // scrolling beneath it, then re-inset so the header itself does not move.
        className={cn(
          'sticky top-0 z-10 -mx-4 -mt-4 rounded-t-[24px] border-b px-4 pb-4 pt-4 transition-colors duration-150 sm:-mx-5 sm:-mt-5 sm:px-5 sm:pt-5',
          headerStuck ? 'border-border/60 bg-card/95 backdrop-blur-md' : 'border-transparent',
        )}
      >
        <div className="flex items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2">
            <Badge variant="secondary">{t('planUi.label')}</Badge>
            <h3 className="truncate text-sm font-medium text-foreground">
              {chatPlanTitle(content) ?? t('planUi.label')}
            </h3>
            {streaming ? (
              <span className="shrink-0 text-xs text-muted-foreground">
                {t('chatResponse.planGenerating')}
              </span>
            ) : null}
          </div>
          <div className="flex shrink-0 items-center gap-1">
            {long ? (
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-expanded={open}
                aria-controls={contentId}
                aria-label={t(open ? 'chatResponse.collapsePlan' : 'chatResponse.expandPlan')}
                onClick={toggle}
              >
                <HugeiconsIcon
                  icon={ArrowDown01Icon}
                  className={cn('t-acc-chevron size-4', open && 'rotate-180')}
                  aria-hidden="true"
                />
              </Button>
            ) : null}
            <ContextMenu open={actionsOpen} onOpenChange={setActionsOpen}>
              <ContextMenuTrigger asChild>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="outline"
                  aria-label={t('chatResponse.planActions')}
                  aria-haspopup="menu"
                  aria-expanded={actionsOpen}
                  onClick={toggleActions}
                >
                  <HugeiconsIcon icon={EllipsisIcon} className="size-4" aria-hidden="true" />
                </Button>
              </ContextMenuTrigger>
              <ContextMenuContent style={{ translate: 'calc(-100% + 4px) 0' }}>
                <ContextMenuGroup>
                  <ContextMenuItem
                    disabled={!complete || busy}
                    onSelect={() =>
                      void perform(() =>
                        window.hearth.clipboard.writeText(`${content.trimEnd()}\n`),
                      )
                    }
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={1.75} aria-hidden="true" />
                    {t('chatResponse.copy')}
                  </ContextMenuItem>
                  <ContextMenuItem disabled={!complete} onSelect={download}>
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={1.75} aria-hidden="true" />
                    {t('chatResponse.download')}
                  </ContextMenuItem>
                  <ContextMenuItem disabled={!complete || busy} onSelect={() => setSaving(true)}>
                    <HugeiconsIcon
                      icon={FolderDownloadIcon}
                      strokeWidth={1.75}
                      aria-hidden="true"
                    />
                    {t('chatResponse.save')}
                  </ContextMenuItem>
                </ContextMenuGroup>
              </ContextMenuContent>
            </ContextMenu>
          </div>
        </div>
      </div>
      {body || !streaming ? (
        <CollapsibleHeightPanel
          id={contentId}
          contentRef={contentRef}
          // The open target stays `'auto'` rather than the measured height so streamed text is
          // never clipped by a height animation chasing it one token behind.
          height={previewHeight ?? 'auto'}
          collapsedWindow={clamped ? `${PLAN_COLLAPSED_HEIGHT}px` : undefined}
          transition={
            streaming || isFirstSettle || reduce
              ? { duration: 0 }
              : {
                  duration:
                    (open ? CHAT_DISCLOSURE_ENTER_DURATION_MS : CHAT_DISCLOSURE_EXIT_DURATION_MS) /
                    1_000,
                  ease: EASE_OUT,
                }
          }
          // The fade belongs on the clipped element: on the full-height content below, the
          // gradient's stops resolve against the unclipped height and land outside the preview.
          className={cn(
            'motion-reduce:transition-none',
            showFade &&
              '[mask-image:linear-gradient(to_bottom,#000_calc(100%_-_96px),transparent)]',
          )}
        >
          <ChatMarkdown
            content={body}
            streaming={streaming}
            threadId={message.threadId}
            codeBlockStateKey={`${message.id}:plan`}
            workspaceId={workspaceId}
            workspacePath={workspacePath}
            onOpenFile={onOpenFile}
          />
        </CollapsibleHeightPanel>
      ) : null}
      {long ? (
        <div className="mt-4 flex justify-center">
          <Button
            type="button"
            variant="outline"
            size="sm"
            aria-expanded={open}
            aria-controls={contentId}
            onClick={toggle}
          >
            {t(open ? 'chatResponse.collapsePlan' : 'chatResponse.expandPlan')}
          </Button>
        </div>
      ) : null}
      {feedback ? (
        <p role="status" className="mt-2 text-sm text-muted-foreground">
          {feedback}
        </p>
      ) : null}
      <Dialog
        open={saving}
        onOpenChange={(open) => {
          if (!busy) setSaving(open);
        }}
      >
        <DialogContent closeLabel={t('chatComposer.close')} className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>{t('chatResponse.save')}</DialogTitle>
            <DialogDescription>{workspacePath ?? t('chatResponse.savePath')}</DialogDescription>
          </DialogHeader>
          <label className="grid gap-1.5">
            <span className="text-xs font-medium text-foreground">
              {t('chatResponse.savePath')}
            </span>
            <Input
              value={path}
              onChange={(event) => setPath(event.target.value)}
              placeholder={filename}
              spellCheck={false}
              disabled={busy}
            />
          </label>
          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy}
              onClick={() => setSaving(false)}
            >
              {t('chatResponse.cancel')}
            </Button>
            <Button
              type="button"
              size="sm"
              disabled={busy || !path.trim()}
              onClick={() =>
                void perform(async () => {
                  const result = await window.hearth.files.writeTextConditional(
                    workspaceId,
                    path.trim(),
                    `${content.trimEnd()}\n`,
                    { kind: 'missing' },
                  );
                  if (result.status !== 'saved') throw new Error(t('chatResponse.fileExists'));
                  setFeedback(t('chatResponse.saved'));
                  setSaving(false);
                })
              }
            >
              {busy ? t('chatResponse.running') : t('chatResponse.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}
