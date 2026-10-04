import { useState, type KeyboardEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { Edit02Icon } from '@hugeicons/core-free-icons';
import type { ChatMessageId, ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Textarea } from '@hearth/ui/components/textarea';
import { useAppStore } from '../../store/app-store';
import { ChatComposerBanner } from './chat-composer-banner';

/** Presents the mutually exclusive follow-up choices for one completed Plan. */
export function ChatPlanActions({
  threadId,
  messageId,
  content,
  modelControls,
  onDismiss,
}: {
  threadId: ThreadId;
  messageId: ChatMessageId;
  content: string;
  modelControls?: ReactNode;
  onDismiss(): void;
}) {
  const { t } = useTranslation();
  const state = useAppStore((store) => store.chatThreads[threadId]);
  const [busy, setBusy] = useState(false);
  /** Starts implementation in the selected destination while keeping failures inside the decision panel. */
  const run = async (newChat: boolean) => {
    if (busy) return;
    setBusy(true);
    try {
      await useAppStore.getState().implementChatPlan(threadId, messageId, content, newChat);
    } finally {
      setBusy(false);
    }
  };
  const disabled = busy || Boolean(state?.mutation) || state?.status === 'running';
  const feedback = state?.draft ?? '';
  const failure = state?.planSubmissionError;
  const error =
    failure?.messageId === messageId ? failure.message || t('planUi.implementationFailed') : '';
  /** Sends feedback as the next Plan turn without exposing the full Composer tool strip. */
  const sendFeedback = () => {
    if (disabled || !feedback.trim()) return;
    void useAppStore.getState().sendChatMessage(threadId);
  };
  const handleFeedbackKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key !== 'Enter' || event.shiftKey || event.nativeEvent.isComposing) return;
    event.preventDefault();
    sendFeedback();
  };
  return (
    <div className="text-[length:var(--ui-font-size)]">
      <div
        aria-label={t('chatResponse.planFollowUp')}
        className="rounded-[22px] border border-border/80 bg-card p-3 shadow-sm dark:shadow-none"
      >
        <div className="mb-2 grid min-h-6 grid-cols-[minmax(0,1fr)_auto] items-start gap-2">
          <h3 className="min-w-0 pt-0.5 font-medium leading-5 text-foreground">
            {t('planUi.implementQuestion')}
          </h3>
          <ChatComposerBanner.Dismiss
            disabled={disabled}
            aria-label={t('planUi.skip')}
            onClick={onDismiss}
          />
        </div>
        <div className="grid gap-1">
          <Button
            type="button"
            variant="ghost"
            disabled={disabled}
            className="h-auto min-h-9 justify-start gap-2 rounded-xl px-2.5 py-1.5 text-left font-normal"
            onClick={() => void run(false)}
          >
            <span className="grid size-6 shrink-0 place-items-center rounded-full border border-border bg-background text-xs text-muted-foreground tabular-nums">
              1
            </span>
            <span className="font-medium">{t('planUi.implementCurrent')}</span>
          </Button>
          <Button
            type="button"
            variant="ghost"
            disabled={disabled}
            className="h-auto min-h-9 justify-start gap-2 rounded-xl px-2.5 py-1.5 text-left font-normal"
            onClick={() => void run(true)}
          >
            <span className="grid size-6 shrink-0 place-items-center rounded-full border border-border bg-background text-xs text-muted-foreground tabular-nums">
              2
            </span>
            <span className="font-medium">{t('planUi.implementNew')}</span>
          </Button>
        </div>
        <div className="mt-2 flex items-end gap-2 rounded-xl bg-muted/45 px-2.5 py-1.5">
          <span
            className="mb-1 grid size-6 shrink-0 place-items-center rounded-full border border-border bg-background text-muted-foreground"
            aria-hidden="true"
          >
            <HugeiconsIcon icon={Edit02Icon} className="size-3.5" />
          </span>
          <Textarea
            value={feedback}
            rows={1}
            disabled={disabled}
            aria-label={t('planUi.feedbackPlaceholder')}
            placeholder={t('planUi.feedbackPlaceholder')}
            className="max-h-24 min-h-8 flex-1 resize-none border-0 bg-transparent px-1 py-1.5 shadow-none focus-visible:border-transparent focus-visible:ring-0 dark:bg-transparent"
            onChange={(event) => useAppStore.getState().setChatDraft(threadId, event.target.value)}
            onKeyDown={handleFeedbackKeyDown}
          />
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="mb-0.5 shrink-0 font-normal"
            disabled={feedback.trim() ? disabled : false}
            onClick={feedback.trim() ? sendFeedback : onDismiss}
          >
            {t(feedback.trim() ? 'chat.send' : 'planUi.skip')}
          </Button>
        </div>
        {error ? (
          <p role="alert" className="pt-2 text-xs text-destructive">
            {error}
          </p>
        ) : null}
      </div>
      {modelControls ? (
        <div className="mt-1.5 flex min-w-0 items-center px-1">{modelControls}</div>
      ) : null}
    </div>
  );
}
