import { useEffect, useState, useRef, useLayoutEffect, useMemo } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowRight01Icon,
  File01Icon,
  LayoutTwoColumnIcon,
  LayoutTwoRowIcon,
  TextWrapIcon,
} from '@hugeicons/core-free-icons';
import type { ChatTurnFileSummary, GitDiffTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { FileTypeIcon } from '../../components/file-type-icon';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import { ChatFilePath } from '../chat/chat-file-path';
import { SingleGitDiffView } from './git-diff-view';
import { useAppStore } from '../../store/app-store';
import { readGitDiffToolbarState, writeGitDiffToolbarState } from './git-diff-preferences';

const HEADER_HEIGHT = 40;

/** Reviews immutable file pairs in one scroll surface, loading only expanded visible sections. */
export function ChatTurnReview({ tab }: { tab: GitDiffTab }) {
  const { t } = useTranslation();
  const [summary, setSummary] = useState<ChatTurnFileSummary | null>();
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [expanded, setExpanded] = useState(() => new Set([tab.source.path]));
  const [view, setView] = useState(() => readGitDiffToolbarState(`turn:${tab.id}`, 'inline'));
  const viewport = useRef<HTMLDivElement>(null);
  const heights = useRef(new Map<string, number>());
  const source = tab.source;
  const threadId = source.kind === 'chat-checkpoint' ? source.threadId : undefined;
  const turnId = source.kind === 'chat-checkpoint' ? source.reviewTurnId : undefined;
  const files = summary?.files ?? [];
  const virtualizer = useVirtualizer({
    count: files.length,
    getScrollElement: () => viewport.current,
    estimateSize: (index) =>
      HEADER_HEIGHT +
      (expanded.has(files[index]!.path) ? (heights.current.get(files[index]!.path) ?? 80) : 0),
    getItemKey: (index) => files[index]!.path,
    overscan: 2,
  });
  const fileIndex = useMemo(() => new Map(files.map((file, index) => [file.path, index])), [files]);
  const activeVirtualizer = useRef(virtualizer);
  activeVirtualizer.current = virtualizer;
  useEffect(() => {
    if (!threadId || !turnId) return;
    let active = true;
    setSummary(undefined);
    setFailed(false);
    void window.hearth.chat
      .action(threadId, { action: 'turn.files', turnId })
      .then((result) => {
        if (active && result.action === 'turn.files') setSummary(result.summary);
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
    };
  }, [threadId, turnId, attempt]);
  useLayoutEffect(() => {
    files.forEach((file, index) =>
      virtualizer.resizeItem(
        index,
        HEADER_HEIGHT + (expanded.has(file.path) ? (heights.current.get(file.path) ?? 80) : 0),
      ),
    );
  }, [expanded, files, virtualizer]);
  useEffect(() => {
    const index = fileIndex.get(source.path);
    if (index === undefined) return;
    setExpanded((current) => new Set(current).add(source.path));
    const frame = requestAnimationFrame(() =>
      activeVirtualizer.current.scrollToIndex(index, { align: 'start' }),
    );
    return () => cancelAnimationFrame(frame);
  }, [source.path, fileIndex]);
  const updateView = (next: typeof view) => {
    setView(next);
    writeGitDiffToolbarState(`turn:${tab.id}`, next);
  };
  const totals = useMemo(
    () =>
      files.reduce(
        (value, file) => ({
          additions: value.additions + (file.additions ?? 0),
          deletions: value.deletions + (file.deletions ?? 0),
        }),
        { additions: 0, deletions: 0 },
      ),
    [files],
  );
  if (failed || summary === null)
    return (
      <div className="p-4">
        {t('chatReview.unavailable')}
        <Button variant="ghost" onClick={() => setAttempt((value) => value + 1)}>
          {t('chatReview.retry')}
        </Button>
      </div>
    );
  if (!summary)
    return (
      <div role="status" className="p-4">
        {t('chatReview.pending')}
      </div>
    );
  return (
    <div
      className="flex h-full min-h-0 min-w-0 flex-1 flex-col text-[length:var(--ui-font-size)]"
      data-turn-review
    >
      <header className="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2">
        <span className="font-medium">{t('chatReview.currentTurn')}</span>
        <span className="tabular-nums text-emerald-500">+{totals.additions}</span>
        <span className="tabular-nums text-destructive">-{totals.deletions}</span>
        <div className="ml-auto flex items-center gap-1">
          <Button
            variant="ghost"
            size="sm"
            onClick={() =>
              setExpanded(expanded.size ? new Set() : new Set(files.map((file) => file.path)))
            }
          >
            {t(expanded.size ? 'chatReview.collapseAllFiles' : 'chatReview.expandAllFiles')}
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t(
              view.layout === 'inline'
                ? 'sourceControl.diffToolbar.switchSideBySide'
                : 'sourceControl.diffToolbar.switchInline',
            )}
            title={t(
              view.layout === 'inline'
                ? 'sourceControl.diffToolbar.switchSideBySide'
                : 'sourceControl.diffToolbar.switchInline',
            )}
            onClick={() =>
              updateView({ ...view, layout: view.layout === 'inline' ? 'side-by-side' : 'inline' })
            }
          >
            <HugeiconsIcon
              icon={view.layout === 'inline' ? LayoutTwoColumnIcon : LayoutTwoRowIcon}
              className="size-4"
            />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={t(
              view.wordWrap
                ? 'sourceControl.diffToolbar.disableWordWrap'
                : 'sourceControl.diffToolbar.enableWordWrap',
            )}
            title={t(
              view.wordWrap
                ? 'sourceControl.diffToolbar.disableWordWrap'
                : 'sourceControl.diffToolbar.enableWordWrap',
            )}
            aria-pressed={view.wordWrap}
            onClick={() => updateView({ ...view, wordWrap: !view.wordWrap })}
          >
            <HugeiconsIcon icon={TextWrapIcon} className="size-4" />
          </Button>
        </div>
      </header>
      {summary.truncated && (
        <p className="px-3 text-muted-foreground">{t('chatReview.truncated')}</p>
      )}
      <div
        ref={viewport}
        className="app-scrollbar min-h-0 min-w-0 flex-1 overflow-auto"
        data-turn-review-viewport
      >
        <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((item) => {
            const file = files[item.index]!;
            const open = expanded.has(file.path);
            const fileTab: GitDiffTab = {
              ...tab,
              source: {
                kind: 'chat-checkpoint',
                threadId: threadId!,
                reviewTurnId: turnId!,
                messageId: summary.messageId!,
                path: file.path,
                ...(file.previousPath ? { previousPath: file.previousPath } : {}),
              },
            };
            return (
              <section
                key={file.path}
                data-review-file={file.path}
                className="absolute left-0 top-0 w-full border-b"
                style={{ transform: `translateY(${item.start}px)`, height: item.size }}
              >
                <div className="flex h-10 min-w-0 items-center gap-2 px-3">
                  <button
                    className="flex min-w-0 flex-1 items-center gap-2 text-left"
                    aria-expanded={open}
                    aria-label={file.path}
                    title={file.previousPath ? `${file.previousPath} → ${file.path}` : file.path}
                    onClick={() =>
                      setExpanded((current) => {
                        const next = new Set(current);
                        if (next.has(file.path)) next.delete(file.path);
                        else next.add(file.path);
                        return next;
                      })
                    }
                  >
                    <HugeiconsIcon
                      icon={ArrowRight01Icon}
                      className={`size-3 shrink-0 text-muted-foreground ${open ? 'rotate-90' : ''}`}
                    />
                    <FileTypeIcon path={file.path} className="size-4 shrink-0" />
                    <ChatFilePath path={file.path} />
                  </button>
                  {file.additions !== null && (
                    <span className="shrink-0 tabular-nums text-emerald-500">
                      +{file.additions}
                    </span>
                  )}
                  {file.deletions !== null && (
                    <span className="shrink-0 tabular-nums text-destructive">
                      -{file.deletions}
                    </span>
                  )}
                  {file.kind !== 'deleted' && (
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t('sourceControl.diffToolbar.openFile')}
                      title={t('sourceControl.diffToolbar.openFile')}
                      onClick={() =>
                        void useAppStore
                          .getState()
                          .openFile(file.path, file.path.split('/').at(-1)!)
                      }
                    >
                      <HugeiconsIcon icon={File01Icon} className="size-3.5" />
                    </Button>
                  )}
                  <CopyFeedbackButton
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t('chatReview.copyRelative')}
                    title={t('chatReview.copyRelative')}
                    onCopy={() => window.hearth.clipboard.writeText(file.path)}
                  />
                </div>
                {open && (
                  <div style={{ height: Math.max(60, item.size - HEADER_HEIGHT) }}>
                    <SingleGitDiffView
                      tab={fileTab}
                      review={{
                        ...view,
                        onHeightChange: (height) => {
                          const next = Math.min(4_000_000, Math.ceil(height));
                          if (Math.abs((heights.current.get(file.path) ?? 80) - next) < 2) return;
                          heights.current.set(file.path, next);
                          activeVirtualizer.current.resizeItem(item.index, HEADER_HEIGHT + next);
                        },
                      }}
                    />
                  </div>
                )}
              </section>
            );
          })}
        </div>
      </div>
    </div>
  );
}
