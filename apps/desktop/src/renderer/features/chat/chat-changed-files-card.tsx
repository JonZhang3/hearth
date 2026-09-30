import { ChatFileTree } from './chat-file-tree';
import { memo, useMemo, useState, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowTurnBackwardIcon, File01Icon } from '@hugeicons/core-free-icons';
import type { ChatTurnFileSummary, ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from '@hearth/ui/components/dialog';
import { useAppStore } from '../../store/app-store';

/** Presents the immutable file delta associated with one completed Turn. */
export const ChatChangedFilesCard = memo(function ChatChangedFilesCard({
  summary,
  threadId,
}: {
  summary: ChatTurnFileSummary;
  threadId: ThreadId;
  defaultExpanded?: boolean;
}) {
  const { t } = useTranslation();
  const openGitDiff = useAppStore((state) => state.openGitDiff);
  const [undoOpen, setUndoOpen] = useState(false);
  const [undoPreview, setUndoPreview] = useState<{
    paths: string[];
    conflicts: string[];
    basedOnSequence: number;
  }>();
  const [undoBusy, setUndoBusy] = useState(false);
  const [undoError, setUndoError] = useState('');
  const [undone, setUndone] = useState(false);
  const undoGeneration = useRef(0);
  const done = undone || summary.undoState === 'done';
  const { additions, deletions, hasLineStats } = useMemo(
    () => ({
      additions: summary.files.reduce((total, file) => total + (file.additions ?? 0), 0),
      deletions: summary.files.reduce((total, file) => total + (file.deletions ?? 0), 0),
      hasLineStats: summary.files.some(
        (file) => file.additions !== null || file.deletions !== null,
      ),
    }),
    [summary.files],
  );
  const canReview =
    summary.source === 'checkpoint' &&
    summary.state !== 'pending' &&
    summary.state !== 'failed' &&
    Boolean(summary.messageId);
  const workspaceId = useAppStore(
    (state) => state.chatThreads[threadId]?.snapshot?.thread.workspaceId,
  );
  const [retrying, setRetrying] = useState(false);
  const [retryError, setRetryError] = useState(false);
  /** Opens the immutable checkpoint or Provider patch associated with one file row. */
  const openFileDiff = (file: ChatTurnFileSummary['files'][number]) => {
    if (canReview && summary.messageId) {
      void openGitDiff(
        {
          kind: 'chat-checkpoint',
          reviewTurnId: summary.turnId,
          threadId,
          messageId: summary.messageId,
          path: file.path,
          ...(file.previousPath ? { previousPath: file.previousPath } : {}),
        },
        file.path,
      );
      return;
    }
    if (summary.source === 'provider' && file.activityId) {
      void openGitDiff(
        { kind: 'chat-activity', threadId, activityId: file.activityId, path: file.path },
        file.path,
      );
    }
  };
  const review = () => {
    const first = summary.files[0];
    if (!first || !summary.messageId) return;
    void openGitDiff(
      {
        kind: 'chat-checkpoint',
        reviewTurnId: summary.turnId,
        threadId,
        messageId: summary.messageId,
        path: first.path,
        ...(first.previousPath ? { previousPath: first.previousPath } : {}),
      },
      first.path,
    );
  };
  const localDraftConflicts = (paths: string[]) =>
    Object.values(useAppStore.getState().fileWorkingCopies)
      .filter(
        (copy) =>
          copy.workspaceId === workspaceId &&
          copy.content !== copy.savedContent &&
          paths.includes(copy.relativePath),
      )
      .map((copy) => copy.relativePath);
  const previewUndo = () => {
    const generation = ++undoGeneration.current;
    setUndoOpen(true);
    setUndoBusy(true);
    setUndoError('');
    setUndoPreview(undefined);
    void window.hearth.chat
      .action(threadId, { action: 'turn.files.undo.preview', turnId: summary.turnId })
      .then((result) => {
        if (generation === undoGeneration.current && result.action === 'turn.files.undo.preview')
          setUndoPreview({
            ...result,
            conflicts: [...new Set([...result.conflicts, ...localDraftConflicts(result.paths)])],
          });
      })
      .catch((error) => {
        if (generation === undoGeneration.current)
          setUndoError(error instanceof Error ? error.message : String(error));
      })
      .finally(() => {
        if (generation === undoGeneration.current) setUndoBusy(false);
      });
  };
  const executeUndo = () => {
    if (!undoPreview) return;
    const dirty = localDraftConflicts(undoPreview.paths);
    if (dirty.length) {
      setUndoPreview({ ...undoPreview, conflicts: dirty });
      return;
    }
    setUndoBusy(true);
    setUndoError('');
    void window.hearth.chat
      .action(threadId, {
        action: 'turn.files.undo.execute',
        turnId: summary.turnId,
        basedOnSequence: undoPreview.basedOnSequence,
      })
      .then((result) => {
        if (result.action === 'turn.files.undo.execute') {
          setUndone(true);
          setUndoOpen(false);
        }
      })
      .catch((error) => {
        setUndoError(error instanceof Error ? error.message : String(error));
        setUndoPreview(undefined);
      })
      .finally(() => setUndoBusy(false));
  };
  if (!summary.files.length && summary.state !== 'failed') return null;
  return (
    <section className="mt-4 w-full self-stretch overflow-hidden rounded-xl border border-border/70 bg-card/45 text-[length:var(--ui-font-size)]">
      <div className="flex min-h-16 flex-wrap items-center gap-3 px-3 py-3">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <span className="flex size-10 shrink-0 items-center justify-center rounded-md bg-background/60">
            <HugeiconsIcon
              icon={File01Icon}
              className="size-5 text-muted-foreground"
              aria-hidden="true"
            />
          </span>
          <span className="min-w-0 flex-1">
            <span className="block font-medium">
              {t('chatResponse.changedFileCount', { count: summary.files.length })}
            </span>
            {hasLineStats ? (
              <span className="mt-0.5 flex gap-2 tabular-nums">
                <span className="text-emerald-500">+{additions}</span>
                <span className="text-destructive">-{deletions}</span>
              </span>
            ) : null}
          </span>
        </div>
        {canReview && (summary.canUndo !== false || done) ? (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={done || undoBusy}
            onClick={previewUndo}
          >
            {t(
              done
                ? 'chatReview.undone'
                : summary.undoState === 'pending'
                  ? 'chatReview.retryUndo'
                  : 'chatReview.undo',
            )}
            <HugeiconsIcon icon={ArrowTurnBackwardIcon} className="size-4" aria-hidden="true" />
          </Button>
        ) : null}
        {canReview ? (
          <Button type="button" variant="outline" size="sm" onClick={review}>
            {t('chatComposer.review')}
          </Button>
        ) : null}
      </div>
      {summary.state === 'failed' && (
        <div role="status" className="flex items-center gap-2 px-3 py-2 text-muted-foreground">
          {t('chatReview.failed')}
          <Button
            variant="ghost"
            size="sm"
            disabled={retrying || !summary.canRetry}
            onClick={() => {
              setRetrying(true);
              setRetryError(false);
              void window.hearth.chat
                .action(threadId, { action: 'turn.files.retry', turnId: summary.turnId })
                .catch(() => setRetryError(true))
                .finally(() => setRetrying(false));
            }}
          >
            {t('chatReview.retry')}
          </Button>
          {retryError && <span role="alert">{t('chatReview.unavailable')}</span>}
        </div>
      )}
      {summary.truncated && (
        <p className="px-3 py-2 text-muted-foreground">{t('chatReview.truncated')}</p>
      )}
      <div className="border-t border-border/70 py-1">
        <ChatFileTree
          flat
          files={summary.files}
          workspaceId={workspaceId}
          onOpen={openFileDiff}
          canOpen={(file) => canReview || Boolean(file.activityId)}
        />
      </div>
      <Dialog
        open={undoOpen}
        onOpenChange={(open) => {
          if (!undoBusy) {
            setUndoOpen(open);
            if (!open) undoGeneration.current += 1;
          }
        }}
      >
        <DialogContent closeLabel={t('chatComposer.close')}>
          <DialogHeader>
            <DialogTitle>{t('chatReview.undoTitle')}</DialogTitle>
            <DialogDescription>{t('chatReview.undoDescription')}</DialogDescription>
          </DialogHeader>
          {undoBusy && !undoPreview && <p role="status">{t('chatReview.undoPreparing')}</p>}
          {undoPreview && (
            <ul className="app-scrollbar max-h-60 overflow-auto text-sm">
              {undoPreview.paths.map((path) => (
                <li key={path} className="break-all py-1">
                  {path}
                </li>
              ))}
            </ul>
          )}
          {Boolean(undoPreview?.conflicts.length) && (
            <div role="alert" className="text-sm text-destructive">
              {t('chatReview.undoConflicts')}
              <ul>
                {undoPreview!.conflicts.map((path) => (
                  <li key={path} className="break-all">
                    {path}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {undoError && (
            <p role="alert" className="text-sm text-destructive">
              {undoError}
            </p>
          )}
          <DialogFooter>
            <Button variant="outline" disabled={undoBusy} onClick={() => setUndoOpen(false)}>
              {t('chatResponse.cancel')}
            </Button>
            {!undoPreview && !undoBusy ? (
              <Button onClick={previewUndo}>{t('chatReview.retry')}</Button>
            ) : (
              <Button
                disabled={undoBusy || !undoPreview || Boolean(undoPreview.conflicts.length)}
                onClick={executeUndo}
              >
                {t('chatReview.undo')}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
});
