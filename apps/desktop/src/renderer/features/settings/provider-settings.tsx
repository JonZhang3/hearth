import { formatTerminalArguments, parseTerminalArguments } from './terminal-arguments';
import {
  type ProviderEnvironmentBinding,
  type ProviderSettingsEntry,
  type ProviderSettingsPatch,
} from '@hearth/contracts';
import { Alert, AlertDescription, AlertTitle } from '@hearth/ui/components/alert';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@hearth/ui/components/alert-dialog';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { Spinner } from '@hearth/ui/components/spinner';
import { Switch } from '@hearth/ui/components/switch';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import {
  Add01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight02Icon,
  CancelCircleIcon,
  CheckmarkCircle02Icon,
  Delete02Icon,
  InformationCircleIcon,
  Loading03Icon,
  Refresh01Icon,
  Settings02Icon,
  UploadCircle01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { memo, useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import { userErrorMessage } from '../../user-error-message';
import { SettingsPageHeader, SettingsRow, SettingsSectionPanel } from './settings-section';

import { useAppStore } from '../../store/app-store';
import { ProviderIcon } from '../providers/provider-icons';
import { ProviderModelEffortPicker } from '../providers/provider-model-effort-picker';
import { ProviderAccountsSectionContent } from './provider-accounts-section';
import { ProviderModelList } from './provider-model-list';
import {
  getProviderStatusPresentation,
  getProviderVersionPresentation,
  type ProviderStatusIconKind,
  type ProviderStatusTone,
} from './provider-presentation';
import { RedactedSensitiveText } from './redacted-sensitive-text';
import { AutoSaveInputRow, AutoSaveTextareaRow } from './settings-auto-save-row';
import {
  readEnvironmentDraft,
  readProviderExpanded,
  writeEnvironmentDraft,
  writeProviderExpanded,
} from './settings-session-state';

type SettingsIcon = typeof Settings02Icon;

const PROVIDER_STATUS_ICONS = {
  check: CheckmarkCircle02Icon,
  alert: AlertCircleIcon,
  info: InformationCircleIcon,
  x: CancelCircleIcon,
} satisfies Record<ProviderStatusIconKind, SettingsIcon>;

const PROVIDER_STATUS_TEXT_CLASSES = {
  success: 'text-muted-foreground',
  danger: 'text-destructive',
  muted: 'text-muted-foreground',
} satisfies Record<ProviderStatusTone, string>;

const PROVIDER_STATUS_DOT_CLASSES = {
  success: 'bg-emerald-500',
  danger: 'bg-destructive',
  muted: 'bg-muted-foreground/50',
} satisfies Record<ProviderStatusTone, string>;

/** Coordinates update preferences and Provider instance management. */
export function ProviderSettings() {
  const { t } = useTranslation();
  const {
    entries,
    applicationSettings,
    applicationSettingsSaving,
    loading,
    refreshingAll,
    refreshingOne,
    error,
    refreshProviders,
    updateApplicationSettings,
  } = useAppStore(
    useShallow((state) => ({
      entries: state.providerEntries,
      applicationSettings: state.providerApplicationSettings,
      applicationSettingsSaving: state.providerApplicationSettingsSaving,
      loading: state.providersLoading,
      refreshingAll: state.providersRefreshingAll,
      refreshingOne: state.providerRefreshingIds.length > 0,
      error: state.providersError,
      refreshProviders: state.refreshProviders,
      updateApplicationSettings: state.updateProviderApplicationSettings,
    })),
  );
  const latestCheckedAt = entries
    .map((entry) => entry.snapshot?.checkedAt)
    .filter((value): value is string => Boolean(value))
    .sort()
    .at(-1);
  const selectableModelCount = entries.reduce(
    (count, entry) =>
      count +
      (entry.config.enabled
        ? (entry.snapshot?.models.filter(({ availability }) => availability !== 'unavailable')
            .length ?? 0)
        : 0),
    0,
  );

  return (
    <div className="flex flex-col gap-8">
      <SettingsPageHeader
        title={t('settings.sections.providers')}
        actions={
          <>
            {latestCheckedAt ? (
              <span className="text-muted-foreground">
                {t('settings.providers.lastChecked', {
                  time: new Date(latestCheckedAt).toLocaleTimeString([], {
                    hour: '2-digit',
                    minute: '2-digit',
                  }),
                })}
              </span>
            ) : null}
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  disabled={refreshingAll || refreshingOne}
                  aria-label={t('settings.providers.refreshAll')}
                  onClick={() => void refreshProviders()}
                >
                  <HugeiconsIcon
                    icon={Refresh01Icon}
                    className={cn(refreshingAll && 'animate-spin')}
                    aria-hidden="true"
                  />
                </Button>
              </TooltipTrigger>
              <TooltipContent
                className="settings-ui-font-size pointer-events-none"
                side="bottom"
                sideOffset={6}
              >
                {t('settings.providers.refreshAll')}
              </TooltipContent>
            </Tooltip>
          </>
        }
      />
      {error ? (
        <Alert variant="destructive">
          <AlertDescription>{userErrorMessage(error, 'userErrors.settings', t)}</AlertDescription>
        </Alert>
      ) : null}

      <SettingsSectionPanel title={t('settings.providers.general')}>
        <SettingsRow
          id="provider-default-chat-model"
          label={t('settings.providers.defaultChatModel')}
          description={t('settings.providers.defaultChatModelDescription')}
        >
          <ProviderModelEffortPicker
            entries={entries}
            value={applicationSettings?.defaultChatModel ?? null}
            ariaLabel={t('settings.providers.defaultChatModel')}
            disabled={!applicationSettings || selectableModelCount === 0}
            presentation="settings"
            onSelectModel={(defaultChatModel) =>
              void updateApplicationSettings({ defaultChatModel })
            }
            onSelectEffort={(defaultChatModel) =>
              void updateApplicationSettings({ defaultChatModel })
            }
            onSelectFastMode={(defaultChatModel) =>
              void updateApplicationSettings({ defaultChatModel })
            }
            onSelectAuto={(defaultChatModel) =>
              void updateApplicationSettings({ defaultChatModel })
            }
            onSelectVariant={(defaultChatModel) =>
              void updateApplicationSettings({ defaultChatModel })
            }
          />
        </SettingsRow>
        <SettingsRow
          id="provider-chat-title-model"
          label={t('settings.providers.chatTitleModel')}
          description={t('settings.providers.chatTitleModelDescription')}
        >
          <ProviderModelEffortPicker
            entries={entries}
            value={applicationSettings?.chatTitleModel ?? null}
            ariaLabel={t('settings.providers.chatTitleModel')}
            disabled={!applicationSettings || applicationSettingsSaving}
            presentation="settings"
            defaultOption={{
              label: t('settings.providers.chatTitleModelDefault'),
              onSelect: () => void updateApplicationSettings({ chatTitleModel: null }),
            }}
            onSelectModel={(chatTitleModel) => void updateApplicationSettings({ chatTitleModel })}
            onSelectEffort={(chatTitleModel) => void updateApplicationSettings({ chatTitleModel })}
            onSelectFastMode={(chatTitleModel) =>
              void updateApplicationSettings({ chatTitleModel })
            }
            onSelectAuto={(chatTitleModel) => void updateApplicationSettings({ chatTitleModel })}
            onSelectVariant={(chatTitleModel) => void updateApplicationSettings({ chatTitleModel })}
          />
        </SettingsRow>
        <SettingsRow
          id="provider-agent-status-hooks"
          label={t('settings.agentStatusHooks.title')}
          description={t('settings.agentStatusHooks.description')}
        >
          <Switch
            checked={applicationSettings?.agentStatusHooksEnabled ?? true}
            aria-label={t('settings.agentStatusHooks.title')}
            disabled={!applicationSettings || applicationSettingsSaving}
            onCheckedChange={(agentStatusHooksEnabled) =>
              void updateApplicationSettings({ agentStatusHooksEnabled }).catch(() => undefined)
            }
          />
        </SettingsRow>
        <SettingsRow
          id="provider-update-checks"
          label={t('settings.providers.updateChecks')}
          description={t('settings.providers.updateChecksDescription')}
        >
          <Switch
            checked={applicationSettings?.checkForUpdates ?? true}
            aria-label={t('settings.providers.updateChecks')}
            disabled={!applicationSettings || applicationSettingsSaving}
            onCheckedChange={(checkForUpdates) =>
              void updateApplicationSettings({ checkForUpdates }).catch(() => undefined)
            }
          />
        </SettingsRow>
      </SettingsSectionPanel>

      <SettingsSectionPanel title={t('settings.sections.providers')}>
        {loading && entries.length === 0 ? (
          <div className="space-y-3 p-5" aria-label={t('settings.providers.loading')}>
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </div>
        ) : entries.length > 0 ? (
          entries.map((entry) => <ProviderEditor key={entry.config.instanceId} entry={entry} />)
        ) : (
          <p className="p-5 text-muted-foreground">{t('settings.providers.empty')}</p>
        )}
      </SettingsSectionPanel>

      <SettingsSectionPanel id="provider-accounts" title={t('settings.providerAccounts.title')}>
        <ProviderAccountsSectionContent />
      </SettingsSectionPanel>
    </div>
  );
}

/** Renders one compact Provider row with progressive configuration disclosure. */
const ProviderEditor = memo(function ProviderEditor({ entry }: { entry: ProviderSettingsEntry }) {
  const { t } = useTranslation();
  const { updateProvider, deleteProvider, refreshProvider, maintainProvider } = useAppStore(
    useShallow((state) => ({
      updateProvider: state.updateProvider,
      deleteProvider: state.deleteProvider,
      refreshProvider: state.refreshProviders,
      maintainProvider: state.maintainProvider,
    })),
  );
  const refreshing = useAppStore(
    (state) =>
      state.providersRefreshingAll || state.providerRefreshingIds.includes(entry.config.instanceId),
  );
  const [expanded, setExpandedState] = useState(() =>
    readProviderExpanded(entry.config.instanceId),
  );
  const setExpanded = useCallback(
    (value: boolean | ((current: boolean) => boolean)) => {
      setExpandedState((current) => {
        const next = typeof value === 'function' ? value(current) : value;
        writeProviderExpanded(entry.config.instanceId, next);
        return next;
      });
    },
    [entry.config.instanceId],
  );
  const [saveError, setSaveError] = useState<string>();
  const maintenanceBusy = useAppStore((state) =>
    state.providerMaintainingIds.includes(entry.config.instanceId),
  );
  const saving = useAppStore((state) => state.providerSavingIds.includes(entry.config.instanceId));
  const statusPresentation = getProviderStatusPresentation(entry);
  const StatusIcon = PROVIDER_STATUS_ICONS[statusPresentation.iconKind];
  const versionPresentation = getProviderVersionPresentation(entry);
  const maintenanceAction =
    !entry.config.enabled || !entry.snapshot
      ? undefined
      : !entry.snapshot.installed
        ? ('install' as const)
        : entry.maintenance.updateAvailable
          ? ('update' as const)
          : undefined;
  const maintenanceMethod = maintenanceAction
    ? entry.maintenance.methods.find(({ actions }) => actions.includes(maintenanceAction))
    : undefined;
  const auth = entry.snapshot?.auth;
  const showAuthMetadata = statusPresentation.labelKey === 'settings.providerStatus.authenticated';
  const statusDetail =
    statusPresentation.detail === 'unknown-auth'
      ? t('settings.providerStatus.details.unknownAuth')
      : statusPresentation.detail === 'login' && auth?.loginCommand
        ? t('settings.providerStatus.details.login', { command: auth.loginCommand })
        : statusPresentation.detail === 'message' && statusPresentation.tone === 'danger'
          ? userErrorMessage(entry.snapshot?.message, 'workspaceErrors.providerUnavailable', t)
          : undefined;

  useEffect(() => {
    const reveal = (event: Event) => {
      const id = (event as CustomEvent<unknown>).detail;
      if (typeof id === 'string' && id.startsWith(`provider-${entry.config.instanceId}-`))
        setExpanded(true);
    };
    window.addEventListener('hearth:settings:reveal', reveal);
    return () => window.removeEventListener('hearth:settings:reveal', reveal);
  }, [entry.config.instanceId]);

  /** Persists one typed patch and retains the draft error beside the affected instance. */
  const commit = async (patch: Omit<ProviderSettingsPatch, 'instanceId'>) => {
    try {
      await updateProvider({ instanceId: entry.config.instanceId, ...patch });
      setSaveError(undefined);
    } catch (reason) {
      setSaveError(userErrorMessage(reason, 'userErrors.settings'));
    }
  };

  const maintain = async () => {
    if (!maintenanceAction || !maintenanceMethod) return;
    try {
      await maintainProvider({
        instanceId: entry.config.instanceId,
        action: maintenanceAction,
        methodId: maintenanceMethod.id,
      });
      setSaveError(undefined);
    } catch (reason) {
      setSaveError(userErrorMessage(reason, 'userErrors.settings'));
    }
  };

  const copyManualUpdate = async () => {
    if (!maintenanceMethod?.commandPreview) return;
    await window.hearth.clipboard.writeText(maintenanceMethod.commandPreview);
  };

  return (
    <div className="border-t border-edge first:border-t-0">
      <div
        id={`provider-${entry.config.instanceId}-status`}
        tabIndex={-1}
        className="flex min-w-0 items-start gap-3 px-4 py-3.5 outline-none sm:px-5"
      >
        <span className="inline-flex h-5 w-3 shrink-0 items-center" aria-hidden="true">
          <span
            className={cn(
              'size-2 rounded-full',
              PROVIDER_STATUS_DOT_CLASSES[statusPresentation.tone],
            )}
          />
        </span>
        <span className="inline-flex h-5 w-4 shrink-0 items-center justify-center">
          <ProviderIcon
            kind={entry.config.kind}
            displayName={entry.config.displayName}
            className="size-4"
          />
        </span>
        <div className="min-w-0 flex-1 space-y-1">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
            <button
              type="button"
              className="min-w-0 truncate text-left font-medium focus-ring"
              onClick={() => setExpanded((value) => !value)}
              aria-expanded={expanded}
            >
              {entry.config.displayName}
            </button>
            {versionPresentation.kind === 'update' ? (
              <span className="inline-flex shrink-0 items-center gap-1 text-muted-foreground">
                <span>{versionPresentation.current}</span>
                <HugeiconsIcon
                  icon={ArrowRight02Icon}
                  className="size-3 text-faint-foreground"
                  aria-hidden="true"
                  strokeWidth={2}
                />
                <span>{versionPresentation.latest}</span>
              </span>
            ) : (
              <span className="truncate text-muted-foreground">
                {versionPresentation.current ?? t('settings.providers.noVersion')}
              </span>
            )}
            {maintenanceAction === 'update' && maintenanceMethod ? (
              maintenanceMethod.direct ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  className="provider-update-attention size-5 rounded-sm text-emerald-600 hover:text-emerald-700 dark:text-emerald-400 dark:hover:text-emerald-300"
                  disabled={maintenanceBusy}
                  aria-label={t('settings.providerStatus.updateTo', {
                    version:
                      versionPresentation.kind === 'update'
                        ? versionPresentation.latest
                        : entry.maintenance.latestVersion,
                  })}
                  title={t('settings.providerStatus.updateTo', {
                    version:
                      versionPresentation.kind === 'update'
                        ? versionPresentation.latest
                        : entry.maintenance.latestVersion,
                  })}
                  onClick={() => void maintain()}
                >
                  <HugeiconsIcon
                    icon={maintenanceBusy ? Loading03Icon : UploadCircle01Icon}
                    className={cn('size-3.5', maintenanceBusy && 'animate-spin')}
                    aria-hidden="true"
                    strokeWidth={2}
                  />
                </Button>
              ) : (
                <CopyFeedbackButton
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  className="provider-update-attention size-5 rounded-sm text-emerald-600 hover:text-emerald-700 dark:text-emerald-400 dark:hover:text-emerald-300"
                  disabled={maintenanceBusy || !maintenanceMethod.commandPreview}
                  aria-label={t('settings.providers.manualUpdate')}
                  title={t('settings.providers.manualUpdate')}
                  onCopy={copyManualUpdate}
                />
              )
            ) : null}
          </div>
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
            <span
              className={cn(
                'inline-flex shrink-0 items-center gap-1.5',
                PROVIDER_STATUS_TEXT_CLASSES[statusPresentation.tone],
              )}
            >
              <HugeiconsIcon
                icon={StatusIcon}
                className="size-3.5 shrink-0"
                aria-hidden="true"
                strokeWidth={2}
              />
              <span>{t(statusPresentation.labelKey)}</span>
            </span>
            {showAuthMetadata && auth?.account ? (
              <>
                <span className="h-3.5 w-px shrink-0 bg-border" aria-hidden="true" />
                <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground">
                  <span className="shrink-0">{t('settings.providerStatus.connectedAs')}</span>
                  <RedactedSensitiveText
                    value={auth.account}
                    revealLabel={t('settings.providerStatus.revealAccount')}
                    hideLabel={t('settings.providerStatus.hideAccount')}
                  />
                </span>
              </>
            ) : null}
            {showAuthMetadata && auth?.label ? (
              <>
                <span className="h-3.5 w-px shrink-0 bg-border" aria-hidden="true" />
                <span className="min-w-0 text-muted-foreground wrap-anywhere">{auth.label}</span>
              </>
            ) : null}
            {statusDetail ? (
              <>
                <span className="h-3.5 w-px shrink-0 bg-border" aria-hidden="true" />
                <span className="min-w-0 text-muted-foreground wrap-anywhere">{statusDetail}</span>
              </>
            ) : null}
          </div>
        </div>
        {maintenanceAction === 'install' && maintenanceMethod ? (
          <Button
            className="self-center"
            variant="outline"
            size="xs"
            disabled={maintenanceBusy}
            onClick={() => void maintain()}
          >
            {maintenanceBusy ? <Spinner data-icon="inline-start" /> : null}
            {t('settings.providers.install')}
          </Button>
        ) : null}
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              className="self-center"
              variant="ghost"
              size="icon-sm"
              disabled={!entry.config.enabled || refreshing}
              aria-label={t('settings.providers.refresh')}
              onClick={() => void refreshProvider(entry.config.instanceId)}
            >
              <HugeiconsIcon
                icon={Refresh01Icon}
                className={cn(refreshing && 'animate-spin')}
                aria-hidden="true"
              />
            </Button>
          </TooltipTrigger>
          <TooltipContent
            className="settings-ui-font-size pointer-events-none"
            side="bottom"
            sideOffset={6}
          >
            {t('settings.providers.refresh')}
          </TooltipContent>
        </Tooltip>
        <Switch
          className="self-center"
          checked={entry.config.enabled}
          disabled={saving}
          aria-label={t('settings.providers.enabled')}
          onCheckedChange={(enabled) => void commit({ enabled })}
        />
        <Button
          className="self-center"
          variant="ghost"
          size="icon-sm"
          aria-label={expanded ? t('settings.providers.collapse') : t('settings.providers.expand')}
          onClick={() => setExpanded((value) => !value)}
        >
          <HugeiconsIcon
            icon={ArrowDown01Icon}
            className={cn('transition-transform duration-200', expanded && 'rotate-180')}
            aria-hidden="true"
          />
        </Button>
      </div>

      {expanded ? (
        <div className="relative overflow-hidden rounded-lg border-y border-edge bg-sunken px-4 py-2 dark:bg-panel before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:h-2 before:bg-linear-to-b before:from-border/40 before:to-transparent before:content-[''] after:pointer-events-none after:absolute after:inset-x-0 after:bottom-0 after:h-2 after:bg-linear-to-t after:from-border/40 after:to-transparent after:content-[''] motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1 motion-safe:duration-200 sm:px-6">
          <AutoSaveInputRow
            id={`provider-${entry.config.instanceId}-name`}
            label={t('settings.providers.displayName')}
            value={entry.config.displayName}
            required
            onCommit={(displayName) => commit({ displayName })}
          />
          <AutoSaveInputRow
            id={`provider-${entry.config.instanceId}-binary`}
            label={t('settings.providers.binaryPath')}
            description={t('settings.providers.binaryPathDescription')}
            value={entry.config.binaryPath}
            required
            onCommit={(binaryPath) => commit({ binaryPath })}
          />
          <AutoSaveInputRow
            id={`provider-${entry.config.instanceId}-terminalLaunchArgs`}
            label={t('settings.providers.terminalLaunchArgs')}
            stacked
            value={formatTerminalArguments(entry.config.terminalLaunchArgs ?? [])}
            validate={(value) => parseTerminalArguments(value) !== null}
            onCommit={async (value) => {
              const args = parseTerminalArguments(value);
              if (args !== null) await commit({ terminalLaunchArgs: args });
            }}
          />
          <ProviderSpecificFields entry={entry} commit={commit} />
          <EnvironmentBindingsEditor entry={entry} commit={commit} />
          <ProviderModelList entry={entry} />
          {maintenanceAction === 'update' &&
          maintenanceMethod &&
          !maintenanceMethod.direct &&
          maintenanceMethod.commandPreview ? (
            <div className="border-t border-edge p-4 sm:px-5">
              <Alert>
                <AlertTitle>{t('settings.providers.manualUpdate')}</AlertTitle>
                <AlertDescription className="space-y-2">
                  <p>
                    {maintenanceMethod.unavailableReason ??
                      t('settings.providers.manualUpdateDescription')}
                  </p>
                  <div className="flex items-center gap-2">
                    <code className="min-w-0 flex-1 truncate rounded bg-muted px-2 py-1 font-mono [font-family:var(--code-font-family)] text-[length:var(--code-font-size)]">
                      {maintenanceMethod.commandPreview}
                    </code>
                    <CopyFeedbackButton
                      type="button"
                      variant="outline"
                      size="icon-xs"
                      aria-label={t('chatResponse.copy')}
                      onCopy={copyManualUpdate}
                    />
                  </div>
                </AlertDescription>
              </Alert>
            </div>
          ) : null}
          {saveError ? (
            <div className="border-t border-edge p-4 sm:px-5">
              <Alert variant="destructive">
                <AlertDescription>{saveError}</AlertDescription>
              </Alert>
            </div>
          ) : null}
          {!entry.isDefault ? (
            <div className="flex items-center justify-end border-t border-edge px-4 py-3 sm:px-5">
              <AlertDialog>
                <AlertDialogTrigger asChild>
                  <Button variant="destructive" size="xs">
                    <HugeiconsIcon icon={Delete02Icon} data-icon="inline-start" />
                    {t('common.delete')}
                  </Button>
                </AlertDialogTrigger>
                <AlertDialogContent className="settings-ui-font-size">
                  <AlertDialogHeader>
                    <AlertDialogTitle>{t('settings.providers.deleteTitle')}</AlertDialogTitle>
                    <AlertDialogDescription>
                      {t('settings.providers.deleteDescription', {
                        name: entry.config.displayName,
                      })}
                    </AlertDialogDescription>
                  </AlertDialogHeader>
                  <AlertDialogFooter>
                    <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
                    <AlertDialogAction
                      variant="destructive"
                      onClick={() => void deleteProvider(entry.config.instanceId)}
                    >
                      {t('common.delete')}
                    </AlertDialogAction>
                  </AlertDialogFooter>
                </AlertDialogContent>
              </AlertDialog>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
});

function ProviderSpecificFields({
  entry,
  commit,
}: {
  entry: ProviderSettingsEntry;
  commit(patch: Omit<ProviderSettingsPatch, 'instanceId'>): Promise<void>;
}) {
  const { t } = useTranslation();
  const id = `provider-${entry.config.instanceId}`;
  if (entry.config.kind === 'codex')
    return (
      <>
        <AutoSaveInputRow
          id={`${id}-homePath`}
          label={t('settings.providers.homePath')}
          value={entry.config.homePath ?? ''}
          placeholder="~/.codex"
          onCommit={(value) => commit({ homePath: value || null })}
        />
        <AutoSaveInputRow
          id={`${id}-shadowHomePath`}
          label={t('settings.providers.shadowHomePath')}
          description={t('settings.providers.shadowHomePathDescription')}
          value={entry.config.shadowHomePath ?? ''}
          placeholder="~/.codex-hearth/personal"
          onCommit={(value) => commit({ shadowHomePath: value || null })}
        />
      </>
    );
  if (entry.config.kind === 'claude')
    return (
      <>
        <AutoSaveInputRow
          id={`${id}-homePath`}
          label={t('settings.providers.homePath')}
          value={entry.config.homePath ?? ''}
          placeholder="~"
          onCommit={(value) => commit({ homePath: value || null })}
        />
        <AutoSaveTextareaRow
          id={`${id}-launchArgs`}
          label={t('settings.providers.launchArgs')}
          description={t('settings.providers.launchArgsDescription')}
          value={entry.config.launchArgs.join('\n')}
          placeholder="--chrome"
          onCommit={(value) =>
            commit({
              launchArgs: value
                .split(/\r?\n/)
                .map((line) => line.trim())
                .filter(Boolean),
            })
          }
        />
      </>
    );
  if (entry.config.kind === 'opencode')
    return (
      <AutoSaveInputRow
        id={`${id}-serverUrl`}
        label={t('settings.providers.serverUrl')}
        description={t('settings.providers.serverUrlDescription')}
        value={entry.config.serverUrl ?? ''}
        placeholder="http://127.0.0.1:4096"
        validate={(value) => !value || isValidUrl(value)}
        onCommit={(value) => commit({ serverUrl: value || null })}
      />
    );
  return (
    <AutoSaveInputRow
      id={`${id}-agentDir`}
      label={t('settings.providers.agentDir')}
      value={entry.config.agentDir ?? ''}
      placeholder="~/.pi/agent"
      onCommit={(value) => commit({ agentDir: value || null })}
    />
  );
}

function EnvironmentBindingsEditor({
  entry,
  commit,
}: {
  entry: ProviderSettingsEntry;
  commit(patch: Omit<ProviderSettingsPatch, 'instanceId'>): Promise<void>;
}) {
  const { t } = useTranslation();
  const restoredDraft = readEnvironmentDraft(entry.config.instanceId);
  const [bindings, setBindings] = useState<ProviderEnvironmentBinding[]>(
    entry.config.environmentBindings,
  );
  const [targetName, setTargetNameState] = useState(restoredDraft.targetName);
  const [sourceName, setSourceNameState] = useState(restoredDraft.sourceName);
  const updateDraft = (target: string, source: string) =>
    writeEnvironmentDraft(entry.config.instanceId, { targetName: target, sourceName: source });
  const setTargetName = (value: string) => {
    setTargetNameState(value);
    updateDraft(value, sourceName);
  };
  const setSourceName = (value: string) => {
    setSourceNameState(value);
    updateDraft(targetName, value);
  };
  useEffect(
    () => setBindings(entry.config.environmentBindings),
    [entry.config.environmentBindings],
  );
  const add = () => {
    const target = targetName.trim();
    const source = sourceName.trim();
    if (
      !isEnvironmentName(target) ||
      !isEnvironmentName(source) ||
      bindings.some((binding) => binding.targetName === target)
    )
      return;
    const next = [...bindings, { targetName: target, sourceName: source }];
    setBindings(next);
    setTargetName('');
    setSourceName('');
    writeEnvironmentDraft(entry.config.instanceId, { targetName: '', sourceName: '' });
    void commit({ environmentBindings: next });
  };
  return (
    <SettingsRow
      id={`provider-${entry.config.instanceId}-environment`}
      label={t('settings.providers.environment')}
      description={t('settings.providers.environmentDescription')}
    >
      <div className="w-full space-y-2 sm:w-96">
        {bindings.map((binding) => (
          <div key={binding.targetName} className="flex items-center gap-2">
            <code className="min-w-0 flex-1 truncate">{binding.targetName}</code>
            <HugeiconsIcon
              icon={ArrowRight02Icon}
              className="size-4 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
            <code className="min-w-0 flex-1 truncate">{binding.sourceName}</code>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label={t('common.delete')}
              onClick={() => {
                const next = bindings.filter((item) => item !== binding);
                setBindings(next);
                void commit({ environmentBindings: next });
              }}
            >
              <HugeiconsIcon icon={Delete02Icon} />
            </Button>
          </div>
        ))}
        <div className="grid grid-cols-[1fr_1fr_auto] gap-2">
          <Input
            value={targetName}
            placeholder={t('settings.providers.targetVariable')}
            aria-label={t('settings.providers.targetVariable')}
            onChange={(event) => setTargetName(event.target.value)}
          />
          <Input
            value={sourceName}
            placeholder={t('settings.providers.systemVariable')}
            aria-label={t('settings.providers.systemVariable')}
            onChange={(event) => setSourceName(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter') add();
            }}
          />
          <Button
            variant="outline"
            size="icon-sm"
            disabled={
              !isEnvironmentName(targetName.trim()) || !isEnvironmentName(sourceName.trim())
            }
            aria-label={t('common.add')}
            onClick={add}
          >
            <HugeiconsIcon icon={Add01Icon} />
          </Button>
        </div>
      </div>
    </SettingsRow>
  );
}

function isValidUrl(value: string): boolean {
  try {
    new URL(value);
    return true;
  } catch {
    return false;
  }
}

function isEnvironmentName(value: string): boolean {
  return /^[A-Za-z_][A-Za-z0-9_]*$/.test(value);
}
