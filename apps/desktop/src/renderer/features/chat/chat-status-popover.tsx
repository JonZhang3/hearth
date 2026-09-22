import { useTranslation } from 'react-i18next';
import type { ChatThread, ThreadId } from '@hearth/contracts';
import { Dialog, DialogContent, DialogTitle } from '@hearth/ui/components/dialog';
import { ChatUsageDetails } from './chat-context-meter';

/** `/status` panel: thread id plus the same context/token usage figures as the inline meter. */
export function ChatStatusPopover({
  threadId,
  usage,
  open,
  onOpenChange,
}: {
  threadId: ThreadId;
  usage: ChatThread['usage'];
  open: boolean;
  onOpenChange(open: boolean): void;
}) {
  const { t } = useTranslation();
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        closeLabel={t('chatComposer.close')}
        aria-describedby={undefined}
        className="max-w-sm"
      >
        <DialogTitle>{t('chatComposer.status')}</DialogTitle>
        <div className="space-y-3 text-[length:var(--ui-font-size)]">
          <div className="flex justify-between gap-3">
            <span className="text-muted-foreground">{t('chatComposer.threadId')}</span>
            <span className="max-w-[60%] truncate font-mono text-xs">{threadId}</span>
          </div>
          {usage ? <ChatUsageDetails usage={usage} /> : null}
        </div>
      </DialogContent>
    </Dialog>
  );
}
