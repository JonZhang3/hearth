import { userErrorMessage } from '../../user-error-message';
import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, Edit02Icon, ListEndIcon } from '@hugeicons/core-free-icons';
import type { ChatMessageId, ChatMessageQueue } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { ChatComposerBanner } from './chat-composer-banner';

/** Keeps pending submissions separate from history until Runtime accepts their Turn. */
export function ChatPendingMessages({
  queue,
  busy,
  editDisabled,
  onAction,
}: {
  queue: ChatMessageQueue;
  busy: boolean;
  editDisabled: boolean;
  onAction(action: 'remove' | 'edit' | 'resume', messageId?: ChatMessageId): void;
}) {
  const { t } = useTranslation();
  const statusId = useId();
  const pauseStatus = queue.paused
    ? [
        t(`chatQueue.reasons.${queue.reason ?? 'blocked'}`),
        queue.error ? userErrorMessage(queue.error, 'userErrors.chat', t) : undefined,
      ]
        .filter(Boolean)
        .join(' ')
    : undefined;

  return (
    <ChatComposerBanner.Root className="px-2 text-[length:var(--ui-font-size)] leading-normal">
      {pauseStatus ? (
        <span id={statusId} role="status" className="sr-only">
          {pauseStatus}
        </span>
      ) : null}
      <ChatComposerBanner.Scroll className="max-h-[min(calc(3lh+2.25rem),30vh)]">
        <ol aria-label={`${t('chatQueue.title')} (${queue.items.length})`} aria-busy={busy}>
          {queue.items.map((item, index) => {
            const attachments =
              (item.document?.images.length ?? 0) + (item.document?.files?.length ?? 0);
            const contexts = item.document?.contexts.length ?? 0;
            const preview = item.content || t('chatQueue.attachmentsOnly');
            const details = [
              preview,
              attachments ? t('chatQueue.attachments', { count: attachments }) : null,
              contexts ? t('chatQueue.contexts', { count: contexts }) : null,
            ]
              .filter(Boolean)
              .join('\n');
            return (
              <li
                key={item.messageId}
                className="flex h-[calc(1lh+0.75rem)] items-center gap-2 px-1"
              >
                <HugeiconsIcon
                  icon={ListEndIcon}
                  className="size-4 shrink-0 -scale-x-100 text-muted-foreground"
                  aria-hidden="true"
                />
                <p className="min-w-0 flex-1 truncate" title={details}>
                  {preview.replace(/\s+/g, ' ')}
                </p>
                <div className="flex shrink-0 items-center gap-1 text-muted-foreground">
                  {queue.paused && index === 0 ? (
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      className="h-6 px-2 text-[length:var(--ui-font-size)]"
                      disabled={busy}
                      title={pauseStatus}
                      aria-describedby={statusId}
                      onClick={() => onAction('resume')}
                    >
                      {t('chatQueue.resume')}
                    </Button>
                  ) : null}
                  <span title={editDisabled ? t('chatQueue.editUnavailable') : t('chatQueue.edit')}>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      disabled={busy || editDisabled}
                      aria-label={t('chatQueue.edit')}
                      onClick={() => onAction('edit', item.messageId)}
                    >
                      <HugeiconsIcon icon={Edit02Icon} className="size-3.5" />
                    </Button>
                  </span>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    disabled={busy}
                    title={t('chatQueue.remove')}
                    aria-label={t('chatQueue.remove')}
                    onClick={() => onAction('remove', item.messageId)}
                  >
                    <HugeiconsIcon icon={Delete02Icon} className="size-3.5" />
                  </Button>
                </div>
              </li>
            );
          })}
        </ol>
      </ChatComposerBanner.Scroll>
    </ChatComposerBanner.Root>
  );
}
