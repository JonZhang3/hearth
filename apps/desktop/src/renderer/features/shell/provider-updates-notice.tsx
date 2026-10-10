import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { ArrowDown01Icon, ArrowRight02Icon, UploadCircle01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import { Spinner } from '@hearth/ui/components/spinner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';
import { availableProviderUpdates, providerUpdateMethod } from '../providers/provider-updates';
import { getProviderVersionLabel } from '../settings/provider-presentation';

/** Exposes available Agent updates above Settings using the shared maintenance operation state. */
export function ProviderUpdatesNotice() {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState(false);
  const { entries, maintainingIds, updatingAll, maintainProvider, updateAll, openSettings } =
    useAppStore(
      useShallow((state) => ({
        entries: state.providerEntries,
        maintainingIds: state.providerMaintainingIds,
        updatingAll: state.providersUpdatingAll,
        maintainProvider: state.maintainProvider,
        updateAll: state.updateAllProviders,
        openSettings: state.openSettings,
      })),
    );
  const updates = availableProviderUpdates(entries, maintainingIds);
  if (!updates.length) return null;
  const icons = updates.filter(
    (entry, index) => updates.findIndex((item) => item.config.kind === entry.config.kind) === index,
  );
  const busy = maintainingIds.length > 0;
  const canUpdateAll = updates.some((entry) => providerUpdateMethod(entry)?.direct);
  return (
    <Collapsible
      open={expanded}
      onOpenChange={setExpanded}
      className="provider-updates-notice rounded-xl bg-update-accent text-[length:var(--ui-font-size)] text-update-accent-foreground"
      data-provider-updates
    >
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className="h-auto min-h-10 w-full justify-start gap-2 px-2.5 py-2 font-normal"
        >
          <HugeiconsIcon icon={UploadCircle01Icon} data-icon="inline-start" aria-hidden="true" />
          <span className="min-w-0 flex-1 truncate text-left">{t('providerUpdates.title')}</span>
          <span className="isolate flex shrink-0 -space-x-1 items-center" aria-hidden="true">
            {icons.map((entry) => (
              <ProviderIcon
                key={entry.config.kind}
                kind={entry.config.kind}
                displayName={entry.config.displayName}
                showTitle={false}
                className="relative size-4 rounded-full bg-update-accent ring-2 ring-update-accent"
              />
            ))}
          </span>
          <HugeiconsIcon
            icon={ArrowDown01Icon}
            className="provider-updates-chevron"
            aria-hidden="true"
          />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div className="flex items-center justify-between gap-2 px-2.5 pb-1">
          <span className="text-muted-foreground">
            {t('providerUpdates.available', { count: updates.length })}
          </span>
          <Button
            variant="ghost"
            size="sm"
            disabled={!canUpdateAll || busy || updatingAll}
            aria-busy={updatingAll}
            onClick={() => void updateAll()}
          >
            {updatingAll ? (
              <Spinner
                data-icon="inline-start"
                aria-hidden="true"
                className="motion-reduce:animate-none"
              />
            ) : null}
            {t('providerUpdates.updateAll')}
          </Button>
        </div>
        <ul className="flex max-h-[min(40vh,240px)] flex-col gap-0.5 overflow-y-auto px-1.5 pb-1.5">
          {updates.map((entry) => {
            const id = entry.config.instanceId;
            const method = providerUpdateMethod(entry);
            const loading = maintainingIds.includes(id);
            const actionLabel = loading
              ? t('providerUpdates.updating', { name: entry.config.displayName })
              : method?.direct
                ? t('providerUpdates.update', { name: entry.config.displayName })
                : t('providerUpdates.manual', { name: entry.config.displayName });
            const current = getProviderVersionLabel(entry.snapshot?.version);
            const latest = getProviderVersionLabel(entry.maintenance.latestVersion);
            return (
              <li
                key={id}
                className="flex min-w-0 items-center gap-2 rounded-lg px-1 py-1"
                data-provider-update={id}
              >
                <ProviderIcon
                  kind={entry.config.kind}
                  displayName={entry.config.displayName}
                  showTitle={false}
                  className="size-4"
                />
                <div className="min-w-0 flex-1">
                  <p className="truncate text-foreground" title={entry.config.displayName}>
                    {entry.config.displayName}
                  </p>
                  {current || latest ? (
                    <p
                      className="truncate text-muted-foreground"
                      title={[current, latest].filter(Boolean).join(' / ')}
                    >
                      {current}
                      {current && latest && current !== latest ? (
                        <HugeiconsIcon
                          icon={ArrowRight02Icon}
                          strokeWidth={1.75}
                          className="mx-1 inline-block size-3 align-text-bottom"
                          aria-hidden="true"
                        />
                      ) : null}
                      {current === latest ? '' : latest}
                    </p>
                  ) : null}
                </div>
                <Tooltip>
                  <TooltipTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={actionLabel}
                      aria-busy={loading}
                      disabled={loading || updatingAll}
                      onClick={() => {
                        if (method?.direct) {
                          void maintainProvider({
                            instanceId: id,
                            action: 'update',
                            methodId: method.id,
                          }).catch(() => undefined);
                        } else {
                          openSettings('providers');
                        }
                      }}
                    >
                      {loading ? (
                        <Spinner aria-hidden="true" className="motion-reduce:animate-none" />
                      ) : (
                        <HugeiconsIcon icon={UploadCircle01Icon} aria-hidden="true" />
                      )}
                    </Button>
                  </TooltipTrigger>
                  <TooltipContent side="top">{actionLabel}</TooltipContent>
                </Tooltip>
              </li>
            );
          })}
        </ul>
      </CollapsibleContent>
    </Collapsible>
  );
}
