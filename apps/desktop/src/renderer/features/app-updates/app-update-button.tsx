import {
  ArrowDown02Icon,
  ReloadIcon,
  Settings02Icon,
  AlertCircleIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { toast } from '@hearth/ui/components/sonner';
import { useTranslation } from 'react-i18next';
import type { AppUpdateSnapshot } from '@hearth/contracts';
import { appUpdateAction, useAppUpdates } from './app-update-state';

export function updateLabelKey(snapshot: AppUpdateSnapshot) {
  if (snapshot.phase === 'error' && !snapshot.error?.retryAction) return 'restartRequired';
  if (snapshot.phase === 'error')
    return snapshot.error?.retryAction === 'download'
      ? 'retryDownload'
      : snapshot.error?.retryAction === 'install'
        ? 'retryInstall'
        : 'failed';
  if (snapshot.phase === 'available')
    return snapshot.mode === 'manual' ? 'manualDownload' : 'download';
  if (snapshot.phase === 'ready') return 'restart';
  return snapshot.phase;
}

/** Keeps update progress local so the workspace tree never subscribes to download ticks. */
export function AppUpdateButton() {
  const { t } = useTranslation();
  const currentSnapshot = useAppUpdates((state) => state.snapshot);
  // Temporary development preview of download progress without network activity.
  const preview = import.meta.env.DEV && currentSnapshot?.mode === 'disabled';
  const snapshot: AppUpdateSnapshot | null = preview
    ? {
        ...currentSnapshot,
        mode: 'automatic',
        phase: 'downloading',
        version: currentSnapshot.currentVersion,
        progress: {
          percent: 42,
          transferred: 42_000_000,
          total: 100_000_000,
          bytesPerSecond: 2_000_000,
        },
      }
    : currentSnapshot;
  if (
    !snapshot ||
    !snapshot.version ||
    snapshot.mode === 'disabled' ||
    ['idle', 'checking', 'up-to-date'].includes(snapshot.phase)
  )
    return null;
  const action = appUpdateAction(snapshot);
  const busy = ['downloading', 'preparing', 'installing'].includes(snapshot.phase);
  const progress = snapshot.phase === 'downloading' ? snapshot.progress : null;
  const label = t(`appUpdates.${updateLabelKey(snapshot)}`, { version: snapshot.version });
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant="default"
          size="icon"
          className="relative"
          aria-label={label}
          aria-disabled={!action}
          aria-busy={busy}
          data-app-update-phase={snapshot.phase}
          onClick={() => {
            if (!action) return;
            void window.hearth.updates[action]().catch(() =>
              toast.error(t('appUpdates.actionFailed')),
            );
          }}
        >
          {progress ? (
            <>
              <svg
                viewBox="0 0 32 32"
                className="absolute top-1/2 left-1/2 size-8 -translate-x-1/2 -translate-y-1/2 -rotate-90"
                role="progressbar"
                aria-label={t('appUpdates.downloading')}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={Math.round(progress.percent)}
              >
                <circle
                  cx="16"
                  cy="16"
                  r="13"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  strokeOpacity={0.25}
                  className="text-primary-foreground"
                />
                <circle
                  cx="16"
                  cy="16"
                  r="13"
                  fill="none"
                  stroke="currentColor"
                  strokeWidth="2"
                  pathLength="100"
                  strokeDasharray={`${progress.percent} 100`}
                  strokeLinecap="round"
                  className="text-primary-foreground"
                />
              </svg>
              <span
                className="text-[length:calc(var(--ui-font-size)*0.65)] leading-none tabular-nums"
                aria-hidden="true"
              >
                {Math.round(progress.percent)}%
              </span>
            </>
          ) : busy ? (
            <Spinner className="motion-reduce:animate-none" aria-hidden="true" />
          ) : (
            <HugeiconsIcon
              icon={
                snapshot.phase === 'error'
                  ? action
                    ? ReloadIcon
                    : AlertCircleIcon
                  : action === 'install'
                    ? ReloadIcon
                    : ArrowDown02Icon
              }
              aria-hidden="true"
            />
          )}
        </Button>
      </TooltipTrigger>
      <TooltipContent side="top" align="end">
        <p>{snapshot.phase === 'available' ? t('appUpdates.available') : label}</p>
        {progress ? (
          <p className="tabular-nums">
            {Math.round(progress.percent)}%
          </p>
        ) : null}
        {snapshot.phase === 'error' ? <p>{t('appUpdates.seeSettings')}</p> : null}
      </TooltipContent>
    </Tooltip>
  );
}

/** Settings fills the row whenever the update button is hidden. */
export function SidebarSettingsActions({ onOpenSettings }: { onOpenSettings(): void }) {
  const { t } = useTranslation();
  return (
    <div className="flex items-center gap-1">
      <Button
        type="button"
        className="min-w-0 flex-1 justify-start font-normal"
        variant="ghost"
        onClick={onOpenSettings}
      >
        <HugeiconsIcon icon={Settings02Icon} data-icon="inline-start" aria-hidden="true" />
        <span>{t('navigation.settings')}</span>
      </Button>
      <AppUpdateButton />
    </div>
  );
}
