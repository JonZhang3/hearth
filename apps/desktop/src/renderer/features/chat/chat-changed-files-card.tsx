import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon, File01Icon } from '@hugeicons/core-free-icons';
import type { ChatMessage, ChatTurnFileSummary, ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { cn } from '@hearth/ui/lib/utils';
import { FileTypeIcon } from '../../components/file-type-icon';
import { useAppStore } from '../../store/app-store';
import { ChatDisclosureMotion } from './chat-disclosure-motion';
import { ChatRevertButton } from './chat-revert-button';

/** Presents the immutable file delta associated with one completed Turn. */
export function ChatChangedFilesCard({
  summary,
  threadId,
  revertMessage,
  defaultExpanded = false,
}: {
  summary: ChatTurnFileSummary;
  threadId: ThreadId;
  revertMessage?: ChatMessage;
  defaultExpanded?: boolean;
}) {
  const { t } = useTranslation();
  const openGitDiff = useAppStore((state) => state.openGitDiff);
  const [expanded, setExpanded] = useState(defaultExpanded && summary.files.length <= 5);
  const additions = summary.files.reduce((total, file) => total + (file.additions ?? 0), 0);
  const deletions = summary.files.reduce((total, file) => total + (file.deletions ?? 0), 0);
  const hasLineStats = summary.files.some(
    (file) => file.additions !== null || file.deletions !== null,
  );
  const canReview = summary.source === 'checkpoint' && Boolean(summary.messageId);
  /** Opens the immutable checkpoint or Provider patch associated with one file row. */
  const openFileDiff = (file: ChatTurnFileSummary['files'][number]) => {
    if (summary.source === 'checkpoint' && summary.messageId) {
      void openGitDiff(
        {
          kind: 'chat-checkpoint',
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
        threadId,
        messageId: summary.messageId,
        path: first.path,
        ...(first.previousPath ? { previousPath: first.previousPath } : {}),
      },
      first.path,
    );
  };
  return (
    <section className="mt-4 w-full self-stretch overflow-hidden rounded-lg border border-border/70 bg-card/45 text-[length:var(--ui-font-size)]">
      <div className="flex min-h-12 items-center gap-2 px-2 py-1.5">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-background/60">
            <HugeiconsIcon
              icon={File01Icon}
              className="size-4.5 text-muted-foreground"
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
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="shrink-0 aria-expanded:bg-transparent"
          aria-label={t('chatResponse.changedFiles')}
          aria-expanded={expanded}
          onClick={() => setExpanded((value) => !value)}
        >
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            className={cn('t-acc-chevron size-4 text-muted-foreground', expanded && 'rotate-90')}
            aria-hidden="true"
          />
        </Button>
        {summary.source === 'checkpoint' && revertMessage?.canRevert ? (
          <ChatRevertButton message={revertMessage} compact />
        ) : null}
        {canReview ? (
          <Button type="button" variant="outline" size="sm" onClick={review}>
            {t('chatComposer.review')}
          </Button>
        ) : null}
      </div>
      <ChatDisclosureMotion open={expanded} className="border-t border-border/70">
        <div className="py-0.5">
          {summary.files.map((file) => {
            const canOpenDiff =
              canReview || (summary.source === 'provider' && Boolean(file.activityId));
            return (
              <button
                key={file.path}
                type="button"
                disabled={!canOpenDiff}
                className="group/file flex min-h-8 w-full items-center gap-2 px-2 py-1 text-left enabled:hover:bg-muted/30 enabled:focus-visible:outline-none enabled:focus-visible:ring-2 enabled:focus-visible:ring-inset enabled:focus-visible:ring-ring/70"
                onClick={() => openFileDiff(file)}
              >
                <FileTypeIcon path={file.path} className="size-4" />
                <span
                  className={cn(
                    'min-w-0 flex-1 truncate text-muted-foreground underline-offset-2',
                    canOpenDiff && 'group-hover/file:underline group-focus-visible/file:underline',
                  )}
                  title={file.path}
                >
                  {file.path}
                </span>
                {file.additions !== null ? (
                  <span className="tabular-nums text-emerald-500">+{file.additions}</span>
                ) : null}
                {file.deletions !== null ? (
                  <span className="tabular-nums text-destructive">-{file.deletions}</span>
                ) : null}
              </button>
            );
          })}
        </div>
      </ChatDisclosureMotion>
    </section>
  );
}
