import { Spinner } from '@hearth/ui/components/spinner';
import { useTranslation } from 'react-i18next';

/** Replaces the Composer while Hearth reconciles the linked native transcript. */
export function ChatHistorySyncNotice() {
  const { t } = useTranslation();
  return <div role="status" aria-busy="true" className="flex min-w-0 items-center gap-4 rounded-2xl border bg-background px-5 py-4 text-[length:var(--ui-font-size)]">
    <Spinner className="size-5 shrink-0 text-muted-foreground" />
    <div className="min-w-0 flex-1 space-y-1">
      <p className="font-medium">{t('providerHistory.syncingTitle')}</p>
      <p className="text-muted-foreground">{t('providerHistory.syncingDescription')}</p>
    </div>
  </div>;
}
