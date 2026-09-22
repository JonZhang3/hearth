import { HugeiconsIcon } from '@hugeicons/react';
import { SquareLock01Icon } from '@hugeicons/core-free-icons';
import type { ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { isChatWriterConflict } from '@hearth/core';

/** Replaces the composer while another application owns the native conversation writer. */
export function ChatWriterNotice({
  threadId,
  inspectionOnly = false,
}: {
  threadId: ThreadId;
  inspectionOnly?: boolean;
}) {
  const { t } = useTranslation();
  const state = useAppStore((store) => store.chatThreads[threadId]);
  const retry = useAppStore((store) => store.retryChatSession);
  const inspect = useAppStore((store) => store.inspectChatSessionAccess);
  const busy = inspectionOnly
    ? state?.sessionAccessInspecting === true
    : state?.mutation === 'retry';
  return (
    <div
      role="status"
      aria-busy={busy}
      className="flex min-w-0 items-center gap-4 rounded-2xl border bg-background px-5 py-4 text-[length:var(--ui-font-size)]"
    >
      <HugeiconsIcon
        icon={SquareLock01Icon}
        className="size-5 shrink-0 text-muted-foreground"
        aria-hidden="true"
      />
      <div className="min-w-0 flex-1 space-y-1">
        <p className="font-medium">{t('chatResponse.writerTitle')}</p>
        <p className="text-muted-foreground">{t('chatResponse.writerDescription')}</p>
        {state?.error && !isChatWriterConflict(state.error) ? (
          <p role="alert" className="text-muted-foreground">
            {t('chatResponse.writerRetryFailed')}
          </p>
        ) : null}
      </div>
      <div className="shrink-0 border-l pl-4">
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={busy || Boolean(state?.mutation)}
          onClick={() => void (inspectionOnly ? inspect(threadId) : retry(threadId))}
        >
          {busy ? <Spinner /> : t('chatResponse.writerRetry')}
        </Button>
      </div>
    </div>
  );
}
