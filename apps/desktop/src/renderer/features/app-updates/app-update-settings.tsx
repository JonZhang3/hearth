import { Button } from '@hearth/ui/components/button';
import { Progress } from '@hearth/ui/components/progress';
import { toast } from '@hearth/ui/components/sonner';
import { useTranslation } from 'react-i18next';
import { SettingsRow } from '../settings/settings-section';
import { appUpdateAction, formatUpdateBytes, useAppUpdates } from './app-update-state';
import { updateLabelKey } from './app-update-button';

export function AppUpdateSettings() {
  const { t } = useTranslation();
  const snapshot = useAppUpdates((state) => state.snapshot);
  const action = snapshot ? appUpdateAction(snapshot) : null;
  const busy =
    snapshot && ['checking', 'downloading', 'preparing', 'installing'].includes(snapshot.phase);
  const unavailable = !snapshot || snapshot.mode === 'disabled';
  return (
    <SettingsRow
      id="general-app-updates"
      label={t('appUpdates.title')}
      description={t('appUpdates.currentVersion', { version: snapshot?.currentVersion ?? '…' })}
      stacked
    >
      <div className="flex w-full flex-col gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="outline"
            size="sm"
            disabled={Boolean(
              unavailable ||
              busy ||
              action ||
              (snapshot?.phase === 'error' && snapshot.error?.retryAction !== 'check'),
            )}
            onClick={() => {
              void window.hearth.updates
                .check()
                .catch(() => toast.error(t('appUpdates.actionFailed')));
            }}
          >
            {t('appUpdates.check')}
          </Button>
          {action && snapshot ? (
            <Button
              size="sm"
              onClick={() => {
                void window.hearth.updates[action]().catch(() =>
                  toast.error(t('appUpdates.actionFailed')),
                );
              }}
            >
              {t(`appUpdates.${updateLabelKey(snapshot)}`, { version: snapshot.version })}
            </Button>
          ) : null}
          {snapshot?.releaseUrl ? (
            <a
              href={snapshot.releaseUrl}
              target="_blank"
              rel="noreferrer"
              className="focus-ring rounded-full text-muted-foreground underline"
            >
              {t('appUpdates.releaseNotes')}
            </a>
          ) : null}
        </div>
        <p role="status" className="text-muted-foreground">
          {unavailable
            ? t('appUpdates.disabled')
            : t(`appUpdates.${updateLabelKey(snapshot)}`, { version: snapshot.version })}
        </p>
        {snapshot?.progress && snapshot.phase === 'downloading' ? (
          <div className="flex flex-col gap-2">
            <Progress value={snapshot.progress.percent} aria-label={t('appUpdates.downloading')} />
            <p className="text-muted-foreground tabular-nums">
              {Math.round(snapshot.progress.percent)}% ·{' '}
              {formatUpdateBytes(snapshot.progress.transferred)} /{' '}
              {formatUpdateBytes(snapshot.progress.total)} ·{' '}
              {formatUpdateBytes(snapshot.progress.bytesPerSecond)}/s
            </p>
          </div>
        ) : null}
        {snapshot?.error ? (
          <p className="break-words text-muted-foreground">{snapshot.error.message}</p>
        ) : null}
      </div>
    </SettingsRow>
  );
}
