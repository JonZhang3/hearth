import { loadSettingsSkillInventory } from './settings-skill-inventory';
import { type DiscoveredProviderSkill, type ProviderSkillInventory } from '@hearth/contracts';
import { Alert, AlertDescription, AlertTitle } from '@hearth/ui/components/alert';
import { Button } from '@hearth/ui/components/button';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { toast } from '@hearth/ui/components/toast';
import { Switch } from '@hearth/ui/components/switch';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import {
  ArrowDown01Icon,
  BookOpen02Icon,
  BotIcon,
  Copy01Icon,
  FolderOpenIcon,
  MoreHorizontalIcon,
  Refresh01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { userErrorMessage } from '../../user-error-message';
import { SettingsPageHeader, SettingsSearchInput, SettingsSectionPanel } from './settings-section';
import { SkillUpdateStatus } from './skill-update-status';

import { useAppStore } from '../../store/app-store';
import { ChatMarkdown } from '../chat/chat-markdown';
import { ProviderIcon } from '../providers/provider-icons';
import {
  GLOBAL_SKILL_GROUPS,
  collectSkillProviders,
  filterSkills,
  type SkillGroupFilter,
} from './skills-filter';

interface SkillsSettingsProps {
  inventory?: ProviderSkillInventory;
  onInventoryChange(inventory: ProviderSkillInventory): void;
}

/** Displays the global Skill inventory reported by enabled Provider instances. */
export function SkillsSettings({ inventory, onInventoryChange }: SkillsSettingsProps) {
  const { t } = useTranslation();
  const [loading, setLoading] = useState(!inventory);
  const [error, setError] = useState<string>();
  const [filter, setFilter] = useState('');
  const [groupFilter, setGroupFilter] = useState<SkillGroupFilter>('all');
  const [providerFilter, setProviderFilter] = useState('all');
  const [selectedSkill, setSelectedSkill] = useState<DiscoveredProviderSkill>();
  const [checkingUpdates, setCheckingUpdates] = useState(false);

  const loadSkills = useCallback(
    async (forceReload: boolean) => {
      setLoading(true);
      setError(undefined);
      try {
        onInventoryChange(await window.hearth.providers.listSkills(forceReload));
      } catch (cause) {
        setError(userErrorMessage(cause, 'userErrors.settings'));
      } finally {
        setLoading(false);
      }
    },
    [onInventoryChange],
  );

  const checkUpdates = useCallback(
    async (force: boolean) => {
      setCheckingUpdates(true);
      setError(undefined);
      try {
        onInventoryChange(await window.hearth.providers.checkSkillUpdates(force));
      } catch (cause) {
        setError(userErrorMessage(cause, 'userErrors.settings'));
      } finally {
        setCheckingUpdates(false);
      }
    },
    [onInventoryChange],
  );

  useEffect(() => {
    let active = true;
    void loadSettingsSkillInventory()
      .then((next) => {
        if (!active) return;
        onInventoryChange(next);
        setLoading(false);
        void checkUpdates(false);
      })
      .catch((cause) => {
        if (active) {
          setError(userErrorMessage(cause, 'userErrors.settings'));
          setLoading(false);
        }
      });
    return () => {
      active = false;
    };
  }, [onInventoryChange, checkUpdates]);

  useEffect(
    () =>
      window.hearth.providers.onSkillsChanged(() => {
        void window.hearth.providers
          .listSkills()
          .then(onInventoryChange)
          .catch(() => undefined);
      }),
    [onInventoryChange],
  );

  const selectedId = selectedSkill?.id;
  useEffect(() => {
    if (selectedId && inventory)
      setSelectedSkill(inventory.skills.find((entry) => entry.id === selectedId));
  }, [inventory, selectedId]);

  const providerOptions = useMemo(
    () => collectSkillProviders(inventory?.skills ?? []),
    [inventory],
  );

  useEffect(() => {
    const availableIds = new Set<string>(providerOptions.map(({ instanceId }) => instanceId));
    if (providerFilter !== 'all' && !availableIds.has(providerFilter)) {
      setProviderFilter('all');
    }
  }, [providerFilter, providerOptions]);

  const filteredSkills = useMemo(
    () =>
      filterSkills(inventory?.skills ?? [], {
        query: filter,
        group: groupFilter,
        providerInstanceIds: providerFilter === 'all' ? [] : [providerFilter],
      }),
    [filter, groupFilter, inventory, providerFilter],
  );
  const groups = GLOBAL_SKILL_GROUPS.map((scope) => ({
    scope,
    skills: filteredSkills.filter((skill) => skill.scope === scope),
  })).filter(({ skills }) => skills.length > 0);
  const failureNames = inventory?.failures.map(({ displayName }) => displayName).join(', ');
  const hasActiveFilters =
    filter.trim().length > 0 || groupFilter !== 'all' || providerFilter !== 'all';

  return (
    <div className="flex flex-col gap-8">
      <div
        id="skills-overview"
        tabIndex={-1}
        className="scroll-mt-24 flex flex-col gap-8 outline-none"
      >
        <SettingsPageHeader
          title={
            <span className="flex items-baseline gap-3" style={{ fontSize: 'inherit' }}>
              <span style={{ fontSize: 'inherit' }}>{t('settings.skills.title')}</span>
              <span className="text-[length:var(--ui-font-size)] font-normal tracking-normal whitespace-nowrap text-muted-foreground tabular-nums">
                {t('settings.skills.count', { count: inventory?.skills.length ?? 0 })}
              </span>
            </span>
          }
          description={t('settings.skills.description')}
        />
        <div data-slot="skill-toolbar" className="flex min-w-0 flex-wrap items-center gap-3">
          <div className="min-w-0 flex-1 basis-64">
            <SettingsSearchInput
              value={filter}
              placeholder={t('settings.skills.filterPlaceholder')}
              aria-label={t('settings.skills.filterPlaceholder')}
              onChange={(event) => setFilter(event.target.value)}
            />
          </div>
          <div
            data-slot="skill-toolbar-actions"
            className="ml-auto flex shrink-0 items-center gap-2"
          >
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  disabled={loading}
                  aria-label={t('settings.skills.refresh')}
                  onClick={() => void loadSkills(true)}
                >
                  <HugeiconsIcon
                    icon={Refresh01Icon}
                    className={cn(loading && 'animate-spin')}
                    aria-hidden="true"
                  />
                </Button>
              </TooltipTrigger>
              <TooltipContent
                className="settings-ui-font-size pointer-events-none"
                side="bottom"
                sideOffset={6}
              >
                {t('settings.skills.refresh')}
              </TooltipContent>
            </Tooltip>
            <Button
              variant="outline"
              size="sm"
              disabled={
                checkingUpdates ||
                inventory?.skills.some((skill) => skill.update?.status === 'checking')
              }
              onClick={() => void checkUpdates(true)}
            >
              {t(
                checkingUpdates
                  ? 'settings.skills.updates.checking'
                  : 'settings.skills.updates.check',
              )}
            </Button>
          </div>
        </div>
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <ToggleGroup
            type="single"
            value={groupFilter}
            spacing={1}
            segmented={false}
            aria-label={t('settings.skills.filters.group')}
            className="max-w-full flex-wrap"
            onValueChange={(value) => {
              if (value) setGroupFilter(value as SkillGroupFilter);
            }}
          >
            {(['all', ...GLOBAL_SKILL_GROUPS] as const).map((scope) => (
              <ToggleGroupItem
                key={scope}
                value={scope}
                className="h-8 rounded-full px-3 text-[length:var(--ui-font-size)] font-normal"
              >
                {t(`settings.skills.filters.${scope}`)}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>

          <Select value={providerFilter} onValueChange={setProviderFilter}>
            <SelectTrigger
              className="max-w-full rounded-full px-3 text-[length:var(--ui-font-size)] font-normal"
              aria-label={t('settings.skills.filters.provider')}
            >
              <SelectValue className="font-normal" />
            </SelectTrigger>
            <SelectContent className="right-0 left-auto w-64 settings-ui-font-size">
              <SelectGroup>
                <SelectItem
                  value="all"
                  textValue={t('settings.skills.filters.allAgents')}
                  label={
                    <>
                      <HugeiconsIcon icon={BotIcon} className="size-3.5" aria-hidden="true" />
                      <span className="truncate">{t('settings.skills.filters.allAgents')}</span>
                    </>
                  }
                  className="font-normal"
                >
                  <HugeiconsIcon icon={BotIcon} className="size-3.5" aria-hidden="true" />
                  <span className="truncate">{t('settings.skills.filters.allAgents')}</span>
                </SelectItem>
                {providerOptions.map((provider) => (
                  <SelectItem
                    key={provider.instanceId}
                    value={provider.instanceId}
                    textValue={provider.displayName}
                    label={
                      <>
                        <ProviderIcon
                          kind={provider.kind}
                          displayName={provider.displayName}
                          showTitle={false}
                          className="size-3.5"
                        />
                        <span className="truncate">{provider.displayName}</span>
                      </>
                    }
                    className="font-normal"
                  >
                    <ProviderIcon
                      kind={provider.kind}
                      displayName={provider.displayName}
                      showTitle={false}
                      className="size-3.5"
                    />
                    <span className="truncate">{provider.displayName}</span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{userErrorMessage(error, 'userErrors.settings', t)}</AlertDescription>
          </Alert>
        ) : null}
        {failureNames ? (
          <Alert>
            <AlertTitle>{t('settings.skills.partialFailureTitle')}</AlertTitle>
            <AlertDescription>
              {t('settings.skills.partialFailureDescription', { providers: failureNames })}
            </AlertDescription>
          </Alert>
        ) : null}
      </div>

      {loading && !inventory ? (
        <div className="space-y-3" aria-label={t('settings.skills.loading')}>
          <Skeleton className="h-20 w-full rounded-2xl" />
          <Skeleton className="h-20 w-full rounded-2xl" />
          <Skeleton className="h-20 w-full rounded-2xl" />
        </div>
      ) : inventory && inventory.skills.length === 0 ? (
        <p className="rounded-2xl border p-5 text-muted-foreground">{t('settings.skills.empty')}</p>
      ) : hasActiveFilters && filteredSkills.length === 0 ? (
        <p className="rounded-2xl border p-5 text-muted-foreground">
          {t('settings.skills.noFilterResults')}
        </p>
      ) : null}

      {groups.map(({ scope, skills }) => (
        <SettingsSectionPanel
          key={scope}
          title={t(`settings.skills.groups.${scope}`, { count: skills.length })}
        >
          {skills.map((skill) => {
            const disabled = !skill.enabled;
            return (
              <button
                type="button"
                key={skill.id}
                id={`skill-${skill.id}`}
                className={cn(
                  'scroll-mt-24 block w-full rounded-lg border-t border-edge px-4 py-3.5 text-left outline-none first:border-t-0 hover:bg-state-hover focus-visible:bg-state-hover sm:px-5',
                  disabled && 'opacity-60',
                )}
                onClick={() => setSelectedSkill(skill)}
              >
                <div className="min-w-0 space-y-1.5">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <h3 className="truncate font-normal tracking-normal text-foreground">
                      {skill.name}
                    </h3>
                    {disabled ? (
                      <span className="rounded-full border px-2 py-0.5 text-[0.75em] text-muted-foreground">
                        {t('settings.skills.disabled')}
                      </span>
                    ) : null}
                    <span className="truncate text-muted-foreground">
                      {skill.sourceName ?? t('settings.skills.updates.unknownSource')}
                    </span>
                    <SkillUpdateStatus skill={skill} />
                  </div>
                  {skill.description ? (
                    <p className="settings-setting-description line-clamp-2 leading-5 text-muted-foreground">
                      {skill.description}
                    </p>
                  ) : null}
                  <SkillProviderBadges skill={skill} />
                </div>
              </button>
            );
          })}
        </SettingsSectionPanel>
      ))}

      <SkillDetailDialog
        skill={selectedSkill}
        onInventoryChange={onInventoryChange}
        onSkillChange={setSelectedSkill}
        onOpenChange={(open) => !open && setSelectedSkill(undefined)}
      />
    </div>
  );
}

function SkillProviderBadges({ skill }: { skill: DiscoveredProviderSkill }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-wrap gap-1.5 pt-0.5">
      {skill.providers.map((provider) => (
        <span
          key={provider.instanceId}
          className={cn(
            'settings-provider-badge inline-flex items-center gap-1 rounded-full border px-1.5 py-0.5 leading-normal text-muted-foreground',
            !provider.enabled && 'border-dashed',
          )}
          title={
            provider.enabled
              ? provider.displayName
              : t('settings.skills.providerDisabled', { provider: provider.displayName })
          }
        >
          <ProviderIcon
            kind={provider.kind}
            displayName={provider.displayName}
            showTitle={false}
            className="size-3"
          />
          <span>{provider.displayName}</span>
        </span>
      ))}
    </div>
  );
}

function skillMarkdownBody(markdown: string): string {
  return markdown.replace(/^---\s*\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/, '').trim();
}

/** Presents one Skill without exposing its native path to Renderer. */
function SkillDetailDialog({
  skill,
  onOpenChange,
  onInventoryChange,
  onSkillChange,
}: {
  skill?: DiscoveredProviderSkill;
  onOpenChange(open: boolean): void;
  onInventoryChange(inventory: ProviderSkillInventory): void;
  onSkillChange(skill: DiscoveredProviderSkill): void;
}) {
  const { t } = useTranslation();
  const [markdown, setMarkdown] = useState<string>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string>();
  const [savingEnabled, setSavingEnabled] = useState(false);
  const [pendingUpdateId, setPendingUpdateId] = useState<string>();
  const updatingSkill = Boolean(skill && pendingUpdateId === skill.id);
  const [metadataOpen, setMetadataOpen] = useState(false);

  useEffect(() => setMetadataOpen(false), [skill?.id]);

  useEffect(() => {
    setMarkdown(undefined);
    setError(undefined);
    if (!skill?.revealable) return;
    let active = true;
    setLoading(true);
    void window.hearth.providers
      .readSkill(skill.id)
      .then(({ markdown: content }) => {
        if (active) setMarkdown(content);
      })
      .catch((cause) => {
        if (active) setError(userErrorMessage(cause, 'userErrors.settings'));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [skill?.id, skill?.source?.updatedAt]);

  const performNativeAction = async (action: 'open' | 'reveal') => {
    if (!skill) return;
    try {
      if (action === 'open') await window.hearth.providers.openSkill(skill.id);
      else await window.hearth.providers.revealSkill(skill.id);
    } catch {
      toast.error(
        action === 'open' ? t('settings.skills.openFailed') : t('settings.skills.revealFailed'),
      );
    }
  };

  const updateSkill = async () => {
    if (!skill || updatingSkill) return;
    const id = skill.id;
    setPendingUpdateId(id);
    try {
      const next = await window.hearth.providers.updateSkill(skill.id);
      onInventoryChange(next);
      const updated = next.skills.find((entry) => entry.id === skill.id);
      if (updated?.update?.status === 'current')
        toast.success(t('settings.skills.updates.updated'));
    } catch (cause) {
      toast.error(userErrorMessage(cause, 'userErrors.settings'));
    } finally {
      setPendingUpdateId((pending) => (pending === id ? undefined : pending));
    }
  };

  const recheckUpdates = async () => {
    try {
      onInventoryChange(await window.hearth.providers.checkSkillUpdates(true));
    } catch (cause) {
      toast.error(userErrorMessage(cause, 'userErrors.settings'));
    }
  };

  const setEnabled = async (enabled: boolean) => {
    if (!skill?.manageable || savingEnabled) return;
    setSavingEnabled(true);
    try {
      const inventory = await window.hearth.providers.setSkillEnabled(skill.id, enabled);
      onInventoryChange(inventory);
      const updated = inventory.skills.find(({ id }) => id === skill.id);
      if (updated) onSkillChange(updated);
    } catch (cause) {
      toast.error(userErrorMessage(cause, 'userErrors.settings'));
    } finally {
      setSavingEnabled(false);
    }
  };

  return (
    <Dialog open={Boolean(skill)} onOpenChange={onOpenChange}>
      <DialogContent
        className="settings-ui-font-size grid h-[min(48rem,calc(100svh-3rem))] grid-rows-[auto_minmax(0,1fr)] gap-0 overflow-hidden p-0 sm:max-w-3xl"
        closeLabel={t('common.close')}
      >
        {skill ? (
          <>
            <DialogHeader className="gap-5 p-6 text-left">
              <div className="flex items-start gap-4">
                <div className="flex size-11 shrink-0 items-center justify-center rounded-xl border bg-sunken">
                  <HugeiconsIcon icon={BookOpen02Icon} className="size-5" aria-hidden="true" />
                </div>
                <div className="min-w-0 flex-1 space-y-2">
                  <DialogTitle className="flex min-w-0 items-baseline gap-2 pr-24 text-xl">
                    <span className="truncate">{skill.name}</span>
                    <span className="font-normal text-muted-foreground">Skill</span>
                  </DialogTitle>
                  <DialogDescription className="max-w-2xl leading-5">
                    {skill.description || t('settings.skills.noDescription')}
                  </DialogDescription>
                  <SkillProviderBadges skill={skill} />
                </div>
              </div>
              <Collapsible
                open={metadataOpen}
                onOpenChange={setMetadataOpen}
                className="relative ml-15 min-w-0 border-t border-edge pt-3"
              >
                <div
                  data-slot="skill-metadata-summary"
                  className={cn(
                    'flex min-w-0 items-center gap-3',
                    metadataOpen && 'absolute top-3 right-0',
                  )}
                >
                  {!metadataOpen ? (
                    <>
                      <div className="min-w-0 flex-1">
                        {skill.source?.url ? (
                          <a
                            href={skill.source.url}
                            className="block truncate text-primary underline underline-offset-4"
                            title={skill.source.repository}
                            onClick={(event) => {
                              event.preventDefault();
                              void window.hearth.openExternal(skill.source!.url!);
                            }}
                          >
                            {skill.source.repository}
                          </a>
                        ) : (
                          <span className="block truncate">
                            {skill.sourceName ?? t('settings.skills.updates.unknownSource')}
                          </span>
                        )}
                      </div>
                      <div className="shrink-0">
                        <SkillUpdateStatus
                          skill={skill}
                          presentation="text"
                          onUpdate={() => void updateSkill()}
                          updating={updatingSkill}
                        />
                      </div>
                    </>
                  ) : null}
                  <CollapsibleTrigger asChild>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      className="ml-auto shrink-0"
                      aria-label={t(
                        `settings.skills.updates.${metadataOpen ? 'collapseDetails' : 'expandDetails'}`,
                      )}
                    >
                      <HugeiconsIcon
                        icon={ArrowDown01Icon}
                        className={cn(metadataOpen && 'rotate-180')}
                        aria-hidden="true"
                      />
                    </Button>
                  </CollapsibleTrigger>
                </div>
                <CollapsibleContent className="flex min-w-0 flex-col gap-3">
                  <dl
                    data-slot="skill-metadata"
                    className="grid min-w-0 grid-cols-[max-content_minmax(0,1fr)] items-baseline gap-x-6 gap-y-2 text-left"
                  >
                    <dt className="text-muted-foreground">
                      {t('settings.skills.updates.labels.source')}
                    </dt>
                    <dd className="min-w-0 pr-10">
                      {skill.source?.url ? (
                        <a
                          href={skill.source.url}
                          className="break-all text-primary underline underline-offset-4"
                          onClick={(event) => {
                            event.preventDefault();
                            void window.hearth.openExternal(skill.source!.url!);
                          }}
                        >
                          {skill.source.repository}
                        </a>
                      ) : (
                        <span>
                          {skill.sourceName ?? t('settings.skills.updates.unknownSource')}
                        </span>
                      )}
                    </dd>
                    {skill.scope !== 'builtin' && skill.update ? (
                      <>
                        <dt className="flex min-h-7 items-center self-start text-muted-foreground">
                          {t('settings.skills.updates.labels.status')}
                        </dt>
                        <dd className="flex min-w-0 items-start gap-3">
                          <div className="min-w-0 flex-1">
                            <SkillUpdateStatus
                              skill={skill}
                              showReason
                              presentation="text"
                              onUpdate={() => void updateSkill()}
                              updating={updatingSkill}
                            />
                          </div>
                          {skill.update.status === 'error' ? (
                            <Button
                              variant="outline"
                              size="sm"
                              className="shrink-0"
                              onClick={() => void recheckUpdates()}
                            >
                              {t('settings.skills.updates.retry')}
                            </Button>
                          ) : null}
                        </dd>
                      </>
                    ) : null}
                    {(
                      [
                        [
                          'checkedAt',
                          skill.scope === 'builtin' ? undefined : skill.update?.checkedAt,
                        ],
                        ['installedAt', skill.source?.installedAt],
                        ['updatedAt', skill.source?.updatedAt],
                      ] as const
                    ).map(([label, value]) =>
                      value ? (
                        <div key={label} className="contents">
                          <dt className="text-muted-foreground">
                            {t(`settings.skills.updates.labels.${label}`)}
                          </dt>
                          <dd className="min-w-0 tabular-nums">
                            <time dateTime={value}>{new Date(value).toLocaleString()}</time>
                          </dd>
                        </div>
                      ) : null,
                    )}
                  </dl>
                  {skill.scope !== 'builtin' && skill.update?.status === 'available' ? (
                    <p className="text-pretty leading-relaxed text-muted-foreground">
                      {t('settings.skills.updates.reinstallDescription')}
                    </p>
                  ) : null}
                </CollapsibleContent>
              </Collapsible>
            </DialogHeader>
            {skill.pluginOwner ? (
              <div className="absolute top-2 right-12">
                <Button
                  variant="ghost"
                  onClick={() => {
                    onOpenChange(false);
                    useAppStore.getState().setSettingsSection('plugins');
                  }}
                >
                  {t('settings.plugins.manageOwner')}
                </Button>
              </div>
            ) : null}
            {skill.manageable || skill.revealable ? (
              <div className="absolute top-2 right-12 flex h-8 items-center gap-1">
                {skill.manageable ? (
                  <Switch
                    checked={skill.enabled}
                    disabled={savingEnabled || skill.update?.status === 'updating'}
                    aria-label={t('settings.skills.enabled')}
                    onCheckedChange={(enabled) => void setEnabled(enabled)}
                  />
                ) : null}
                {skill.revealable ? (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t('settings.skills.moreActions')}
                      >
                        <HugeiconsIcon icon={MoreHorizontalIcon} aria-hidden="true" />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="w-52">
                      <DropdownMenuItem onSelect={() => void performNativeAction('open')}>
                        <HugeiconsIcon icon={BookOpen02Icon} aria-hidden="true" />
                        {t('settings.skills.open')}
                      </DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => void performNativeAction('reveal')}>
                        <HugeiconsIcon icon={FolderOpenIcon} aria-hidden="true" />
                        {t('settings.skills.reveal')}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        disabled={!markdown}
                        onSelect={() => {
                          if (!markdown) return;
                          void window.hearth.clipboard.writeText(markdown);
                          toast.success(t('settings.skills.copySucceeded'));
                        }}
                      >
                        <HugeiconsIcon icon={Copy01Icon} aria-hidden="true" />
                        {t('settings.skills.copyMarkdown')}
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                ) : null}
              </div>
            ) : null}
            <div className="app-scrollbar min-h-0 overflow-y-auto border-t bg-well p-6">
              {loading ? (
                <div className="space-y-3" aria-label={t('settings.skills.loadingContent')}>
                  <Skeleton className="h-5 w-3/4" />
                  <Skeleton className="h-5 w-full" />
                  <Skeleton className="h-32 w-full" />
                </div>
              ) : error ? (
                <Alert variant="destructive">
                  <AlertDescription>
                    {userErrorMessage(error, 'userErrors.settings', t)}
                  </AlertDescription>
                </Alert>
              ) : markdown ? (
                <ChatMarkdown
                  content={skillMarkdownBody(markdown)}
                  streaming={false}
                  codeBlockStateKey={`skill-${skill.id}`}
                  onOpenFile={() => undefined}
                />
              ) : (
                <p className="text-muted-foreground">
                  {skill.description || t('settings.skills.contentUnavailable')}
                </p>
              )}
            </div>
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
