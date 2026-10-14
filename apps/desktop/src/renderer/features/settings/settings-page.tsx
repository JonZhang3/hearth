import { SkillUpdateStatus } from './skill-update-status';
import { McpSettings } from './mcp-settings';
import { userErrorMessage } from '../../user-error-message';
import { COLOR_THEMES } from '@hearth/ui/lib/color-themes';
import { ColorThemeSettings } from './color-theme-settings';
import { SshSettings } from './ssh-settings';
import { DEFAULT_UI_FONT_FAMILY, DEFAULT_CODE_FONT_FAMILY } from '../../theme/typography-state';
import { FontFamilyInput } from './font-family-input';
import {
  SettingsPageHeader,
  SettingsSearchInput,
  SettingsSectionPanel,
  SettingsRow,
} from './settings-section';
import { ShortcutSettings } from '../shortcuts/shortcut-settings';
import { ArchivedChatsSettings } from './archived-chats-settings';
import { Archive02Icon } from '@hugeicons/core-free-icons';
import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import {
  Add01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowLeft01Icon,
  ArrowRight02Icon,
  BotIcon,
  BookOpen02Icon,
  CancelCircleIcon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  Delete01Icon,
  GitCompareArrowsIcon,
  FolderOpenIcon,
  InformationCircleIcon,
  KeyboardIcon,
  LayoutTwoColumnIcon,
  LayoutTwoRowIcon,
  Loading03Icon,
  McpServerIcon,
  MoreHorizontalIcon,
  Notification01Icon,
  PaintBoardIcon,
  Refresh01Icon,
  Search01Icon,
  ServerStack01Icon,
  Settings02Icon,
  UploadCircle01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  MAX_COMMIT_MESSAGE_PROMPT_LENGTH,
  type AvailableExternalApplication,
  type ExternalApplicationId,
  type NotificationPermissionStatus,
  type NotificationTiming,
  type ProviderSettingsEntry,
  type ProviderSettingsPatch,
  type DiscoveredProviderSkill,
  type ProviderSkillInventory,
  type ProviderKind,
  type ProviderEnvironmentBinding,
} from '@hearth/contracts';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@hearth/ui/components/alert';
import { Button } from '@hearth/ui/components/button';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import { Field, FieldError, FieldLabel } from '@hearth/ui/components/field';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import { Spinner } from '@hearth/ui/components/spinner';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import {
  Sidebar,
  SidebarContent,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
} from '@hearth/ui/components/sidebar';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { Slider } from '@hearth/ui/components/slider';
import { toast } from '@hearth/ui/components/sonner';
import { Switch } from '@hearth/ui/components/switch';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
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
import { cn } from '@hearth/ui/lib/utils';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';

import { useAppStore, type LanguagePreference, type SettingsSection } from '../../store/app-store';
import type { Theme } from '../../theme/theme-state';
import {
  MAX_CODE_FONT_SIZE,
  MAX_UI_FONT_SIZE,
  MIN_CODE_FONT_SIZE,
  MIN_UI_FONT_SIZE,
  clampFontSize,
} from '../../theme/typography-state';
import { ExternalApplicationIcon } from '../external-applications/external-application-icon';
import { resolveDefaultExternalApplication } from '../external-applications/external-application-preference';
import type { DiffLayoutPreference } from '../files/git-diff-preferences';
import {
  MAX_AUTO_SAVE_DELAY_MS,
  MIN_AUTO_SAVE_DELAY_MS,
  type AutoSaveMode,
} from '../files/auto-save-preferences';
import { SETTINGS_NAVIGATION_GROUPS } from './settings-navigation';
import { filterSettingsSearchItems, type SettingsSearchItem } from './settings-search';
import {
  collectSkillProviders,
  filterSkills,
  GLOBAL_SKILL_GROUPS,
  type SkillGroupFilter,
} from './skills-filter';
import { ProviderIcon } from '../providers/provider-icons';
import { ChatMarkdown } from '../chat/chat-markdown';
import { ProviderAccountsSectionContent } from './provider-accounts-section';
import { ProviderModelList } from './provider-model-list';
import { ProviderModelEffortPicker } from '../providers/provider-model-effort-picker';
import {
  getProviderStatusPresentation,
  getProviderVersionPresentation,
  type ProviderStatusIconKind,
  type ProviderStatusTone,
} from './provider-presentation';
import { RedactedSensitiveText } from './redacted-sensitive-text';
import {
  resolveNotificationPermissionPresentation,
  type NotificationPermissionPresentation,
} from './notification-permission-presentation';
import { NOTIFICATION_SOUND_OPTIONS, playNotificationSound } from '../notification-sound';
import type { NotificationSoundId } from './notification-preferences';
import {
  readEnvironmentDraft,
  readProviderExpanded,
  readSettingsScrollTop,
  readSettingsSearchQuery,
  writeEnvironmentDraft,
  writeProviderExpanded,
  writeSettingsScrollTop,
  writeSettingsSearchQuery,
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

const SECTIONS: ReadonlyArray<{ id: SettingsSection; icon: SettingsIcon }> = [
  { id: 'general', icon: Settings02Icon },
  { id: 'notifications', icon: Notification01Icon },
  { id: 'appearance', icon: PaintBoardIcon },
  { id: 'shortcuts', icon: KeyboardIcon },
  { id: 'git-source-control', icon: GitCompareArrowsIcon },
  { id: 'ssh', icon: ServerStack01Icon },
  { id: 'providers', icon: BotIcon },
  { id: 'skills', icon: BookOpen02Icon },
  { id: 'mcp', icon: McpServerIcon },
  { id: 'archived-chats', icon: Archive02Icon },
];

const LANGUAGES: ReadonlyArray<{ value: LanguagePreference; label: string }> = [
  { value: 'system', label: 'System' },
  { value: 'en', label: 'English' },
  { value: 'ja', label: '日本語' },
  { value: 'zh-CN', label: '简体中文' },
  { value: 'zh-TW', label: '繁體中文（台灣）' },
  { value: 'zh-HK', label: '繁體中文（香港）' },
];

const THEMES: readonly Theme[] = ['system', 'light', 'dark'];
const DIFF_LAYOUTS: readonly DiffLayoutPreference[] = ['side-by-side', 'inline'];
/** Maps each diff layout to the same visual language used by the diff editor. */
const DIFF_LAYOUT_ICONS = {
  'side-by-side': LayoutTwoColumnIcon,
  inline: LayoutTwoRowIcon,
} satisfies Record<DiffLayoutPreference, SettingsIcon>;

/** Renders Settings with fixed navigation and state-driven section content. */
export function SettingsPage() {
  const { t } = useTranslation();
  const [query, setQueryState] = useState(readSettingsSearchQuery);
  const [skillInventory, setSkillInventory] = useState<ProviderSkillInventory>();
  const mainRef = useRef<HTMLElement>(null);
  const setQuery = useCallback((value: string) => {
    writeSettingsSearchQuery(value);
    setQueryState(value);
  }, []);
  const { section, entries, externalApplications, setSection, closeSettings } = useAppStore(
    useShallow((state) => ({
      section: state.settingsSection,
      entries: state.providerEntries,
      externalApplications: state.availableExternalApplications,
      setSection: state.setSettingsSection,
      closeSettings: state.closeSettings,
    })),
  );

  const searchItems = useMemo(
    () => buildSettingsSearchItems(t, entries, externalApplications, skillInventory?.skills ?? []),
    [entries, externalApplications, skillInventory, t],
  );
  const searchResults = useMemo(
    () => filterSettingsSearchItems(searchItems, query),
    [query, searchItems],
  );
  useEffect(() => {
    let active = true;
    void window.hearth.providers
      .listSkills(false)
      .then((inventory) => {
        if (active) setSkillInventory(inventory);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, []);
  useLayoutEffect(() => {
    mainRef.current?.scrollTo({ top: readSettingsScrollTop(section) });
    return () => writeSettingsScrollTop(section, mainRef.current?.scrollTop ?? 0);
  }, [section]);

  /** Opens a search result after the destination section has rendered. */
  const openSearchResult = (item: SettingsSearchItem) => {
    setSection(item.section);
    setQuery('');
    requestAnimationFrame(() => {
      window.dispatchEvent(new CustomEvent('hearth:settings:reveal', { detail: item.id }));
      requestAnimationFrame(() => {
        const target = document.getElementById(item.id);
        target?.scrollIntoView({ behavior: 'smooth', block: 'center' });
        target?.focus({ preventScroll: true });
      });
    });
  };

  return (
    <SidebarProvider
      className="settings-ui-font-size h-svh min-h-0 bg-sidebar"
      style={{ '--sidebar-width': '16rem' } as React.CSSProperties}
      open
      onOpenChange={() => undefined}
    >
      <SettingsSidebar
        activeSection={section}
        query={query}
        results={searchResults}
        onBack={closeSettings}
        onQueryChange={setQuery}
        onSectionChange={(nextSection) => {
          setQuery('');
          setSection(nextSection);
        }}
        onResultSelect={openSearchResult}
      />

      <div className="relative flex h-full min-h-0 min-w-0 flex-1 bg-sidebar md:py-2 md:pr-2">
        <SidebarInset className="z-10 flex h-full min-h-0 flex-col overflow-hidden md:rounded-2xl md:shadow-sm">
          <div className="window-drag-region h-13 shrink-0" />

          <main
            ref={mainRef}
            className="app-scrollbar min-h-0 flex-1 overflow-y-auto p-6 pb-20 sm:p-8 sm:pb-20"
          >
            <div className="mx-auto flex w-full max-w-3xl flex-col gap-8">
              {['general', 'notifications', 'appearance', 'git-source-control'].includes(
                section,
              ) ? (
                <SettingsPageHeader title={t(`settings.sections.${section}`)} />
              ) : null}
              {section === 'archived-chats' ? <ArchivedChatsSettings /> : null}
              {section === 'shortcuts' ? <ShortcutSettings /> : null}
              {section === 'general' ? <GeneralSettings /> : null}
              {section === 'notifications' ? <NotificationSettings /> : null}
              {section === 'appearance' ? <AppearanceSettings /> : null}
              {section === 'git-source-control' ? <GitSourceControlSettings /> : null}
              {section === 'ssh' ? <SshSettings /> : null}
              {section === 'providers' ? <ProviderSettings /> : null}
              {section === 'mcp' ? <McpSettings entries={entries} /> : null}
              {section === 'skills' ? (
                <SkillsSettings inventory={skillInventory} onInventoryChange={setSkillInventory} />
              ) : null}
            </div>
          </main>
        </SidebarInset>
      </div>
    </SidebarProvider>
  );
}

interface SettingsSidebarProps {
  activeSection: SettingsSection;
  query: string;
  results: readonly SettingsSearchItem[];
  onBack(): void;
  onQueryChange(query: string): void;
  onSectionChange(section: SettingsSection): void;
  onResultSelect(item: SettingsSearchItem): void;
}

/** Renders fixed Settings navigation and cross-section search. */
function SettingsSidebar({
  activeSection,
  query,
  results,
  onBack,
  onQueryChange,
  onSectionChange,
  onResultSelect,
}: SettingsSidebarProps) {
  const { t } = useTranslation();

  return (
    <Sidebar className="select-none" collapsible="none">
      <SidebarHeader className="shrink-0 gap-2 p-0">
        <div className="window-drag-region h-13 shrink-0" />
        <div className="px-2">
          <Button
            className="window-no-drag w-full justify-start font-normal text-muted-foreground hover:bg-sidebar-hover dark:hover:bg-sidebar-hover"
            variant="ghost"
            size="default"
            onClick={onBack}
          >
            <HugeiconsIcon icon={ArrowLeft01Icon} data-icon="inline-start" aria-hidden="true" />
            {t('common.back')}
          </Button>
        </div>
        <Command className="h-auto w-full rounded-none bg-transparent p-2" shouldFilter={false}>
          <InputGroup>
            <InputGroupAddon>
              <HugeiconsIcon icon={Search01Icon} aria-hidden="true" strokeWidth={1.75} />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              value={query}
              placeholder={t('settings.search.placeholder')}
              aria-label={t('settings.search.placeholder')}
              onChange={(event) => onQueryChange(event.target.value)}
            />
          </InputGroup>
          {query.trim() ? (
            <CommandList className="max-h-80 pt-2">
              <CommandEmpty>{t('settings.search.noResults')}</CommandEmpty>
              {results.length > 0 ? (
                <CommandGroup>
                  {results.map((item) => {
                    const icon =
                      SECTIONS.find((candidate) => candidate.id === item.section)?.icon ??
                      Settings02Icon;
                    return (
                      <CommandItem
                        key={item.id}
                        value={item.id}
                        onSelect={() => onResultSelect(item)}
                      >
                        <HugeiconsIcon icon={icon} aria-hidden="true" />
                        <span className="min-w-0 flex-1">
                          <span className="block truncate">{item.label}</span>
                          <span className="block truncate text-muted-foreground">
                            {item.sectionLabel}
                          </span>
                        </span>
                      </CommandItem>
                    );
                  })}
                </CommandGroup>
              ) : null}
            </CommandList>
          ) : null}
        </Command>
      </SidebarHeader>

      {!query.trim() ? (
        <SidebarContent>
          {SETTINGS_NAVIGATION_GROUPS.map((group) => (
            <SidebarGroup className="py-1.5" key={group.labelKey}>
              <SidebarGroupLabel className="h-6 px-2 font-normal tracking-normal text-muted-foreground/60">
                {t(group.labelKey)}
              </SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  {group.sections.map((section) => {
                    const item = SECTIONS.find((candidate) => candidate.id === section)!;
                    return (
                      <SidebarMenuItem key={item.id}>
                        <SidebarMenuButton
                          className="gap-2.5 font-normal data-[active=true]:font-normal"
                          isActive={activeSection === item.id}
                          onClick={() => onSectionChange(item.id)}
                        >
                          <HugeiconsIcon icon={item.icon} aria-hidden="true" strokeWidth={1.75} />
                          <span>{t(`settings.sections.${item.id}`)}</span>
                        </SidebarMenuButton>
                      </SidebarMenuItem>
                    );
                  })}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          ))}
        </SidebarContent>
      ) : null}
    </Sidebar>
  );
}

/** Configures general application preferences. */
function GeneralSettings() {
  const { t } = useTranslation();
  const {
    languagePreference,
    availableExternalApplications,
    externalApplicationsLoading,
    externalApplicationsError,
    defaultExternalApplicationId,
    autoSaveMode,
    autoSaveDelayMs,
    setLanguagePreference,
    loadExternalApplications,
    setDefaultExternalApplication,
    setAutoSaveMode,
    setAutoSaveDelayMs,
  } = useAppStore(
    useShallow((state) => ({
      languagePreference: state.languagePreference,
      availableExternalApplications: state.availableExternalApplications,
      externalApplicationsLoading: state.externalApplicationsLoading,
      externalApplicationsError: state.externalApplicationsError,
      defaultExternalApplicationId: state.defaultExternalApplicationId,
      autoSaveMode: state.autoSaveMode,
      autoSaveDelayMs: state.autoSaveDelayMs,
      setLanguagePreference: state.setLanguagePreference,
      loadExternalApplications: state.loadExternalApplications,
      setDefaultExternalApplication: state.setDefaultExternalApplication,
      setAutoSaveMode: state.setAutoSaveMode,
      setAutoSaveDelayMs: state.setAutoSaveDelayMs,
    })),
  );
  const effectiveExternalApplicationId = resolveDefaultExternalApplication(
    defaultExternalApplicationId,
    availableExternalApplications,
  );

  useEffect(() => {
    void loadExternalApplications();
  }, [loadExternalApplications]);

  return (
    <>
      <SettingsSectionPanel>
        <SettingsRow
          id="general-language"
          label={t('settings.language.title')}
          description={t('settings.language.description')}
        >
          <Select
            className="w-full sm:w-48"
            value={languagePreference}
            onValueChange={(value) => void setLanguagePreference(value as LanguagePreference)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.language.label')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {LANGUAGES.map((language) => (
                  <SelectItem key={language.value} value={language.value}>
                    {language.value === 'system' ? t('settings.theme.system') : language.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        <SettingsRow
          id="general-auto-save"
          label={t('settings.autoSave.title')}
          description={t('settings.autoSave.description')}
        >
          <Select
            className="w-full sm:w-52"
            value={autoSaveMode}
            onValueChange={(value) => setAutoSaveMode(value as AutoSaveMode)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.autoSave.title')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {(['off', 'after-delay', 'on-focus-change', 'on-window-change'] as const).map(
                  (mode) => (
                    <SelectItem key={mode} value={mode}>
                      {t(`settings.autoSave.${mode}`)}
                    </SelectItem>
                  ),
                )}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        {autoSaveMode === 'after-delay' ? (
          <SettingsRow
            id="general-auto-save-delay"
            label={t('settings.autoSave.delayTitle')}
            description={t('settings.autoSave.delayDescription')}
          >
            <Input
              className="w-full sm:w-32"
              type="number"
              min={MIN_AUTO_SAVE_DELAY_MS}
              max={MAX_AUTO_SAVE_DELAY_MS}
              step={100}
              value={autoSaveDelayMs}
              onChange={(event) => setAutoSaveDelayMs(Number(event.target.value))}
              aria-label={t('settings.autoSave.delayTitle')}
            />
          </SettingsRow>
        ) : null}
        <SettingsRow
          id="general-default-open-application"
          label={t('settings.defaultOpenApplication.title')}
          description={
            externalApplicationsError ? (
              <span className="text-destructive">{t('settings.defaultOpenApplication.error')}</span>
            ) : (
              t('settings.defaultOpenApplication.description')
            )
          }
        >
          <Select
            className="w-full sm:w-56"
            value={effectiveExternalApplicationId ?? undefined}
            disabled={externalApplicationsLoading || availableExternalApplications.length === 0}
            onValueChange={(value) => setDefaultExternalApplication(value as ExternalApplicationId)}
          >
            <SelectTrigger
              className="w-full"
              aria-label={t('settings.defaultOpenApplication.label')}
            >
              <SelectValue
                placeholder={t(
                  externalApplicationsLoading
                    ? 'settings.defaultOpenApplication.loading'
                    : 'settings.defaultOpenApplication.empty',
                )}
              />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {availableExternalApplications.map((application) => (
                  <SelectItem
                    key={application.id}
                    value={application.id}
                    textValue={application.label}
                    label={
                      <>
                        <ExternalApplicationIcon application={application} />
                        <span>{application.label}</span>
                      </>
                    }
                  >
                    <ExternalApplicationIcon application={application} />
                    <span>{application.label}</span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
      </SettingsSectionPanel>
    </>
  );
}

/** Configures generic native notification delivery and Agent interaction categories. */
function NotificationSettings() {
  const { t } = useTranslation();
  const { preferences, setPreference } = useAppStore(
    useShallow((state) => ({
      preferences: state.notificationPreferences,
      setPreference: state.setNotificationPreference,
    })),
  );
  const disabled = preferences.timing === 'never';
  const [soundVolumeDraft, setSoundVolumeDraft] = useState(preferences.soundVolume);
  const [systemStatus, setSystemStatus] = useState<NotificationPermissionStatus>();
  const [checking, setChecking] = useState(false);
  const refreshStatus = useCallback(async () => {
    setChecking(true);
    try {
      setSystemStatus(await window.hearth.notifications.getPermissionStatus());
    } finally {
      setChecking(false);
    }
  }, []);

  useEffect(() => {
    void refreshStatus();
    window.addEventListener('focus', refreshStatus);
    return () => window.removeEventListener('focus', refreshStatus);
  }, [refreshStatus]);

  useEffect(() => setSoundVolumeDraft(preferences.soundVolume), [preferences.soundVolume]);

  /** Requests native permission and refreshes the authoritative system state. */
  const requestNotificationPermission = async () => {
    setChecking(true);
    try {
      setSystemStatus(await window.hearth.notifications.requestPermission());
      setSystemStatus(await window.hearth.notifications.getPermissionStatus());
    } finally {
      setChecking(false);
    }
  };
  const permissionPresentation = resolveNotificationPermissionPresentation(
    systemStatus,
    preferences.timing,
  );

  /** Opens the operating-system notification pane. */
  const openNotificationSettings = () => {
    void window.hearth.notifications.openSystemSettings();
  };

  /** Persists a sound choice and previews bundled sounds from the start. */
  const selectNotificationSound = async (sound: NotificationSoundId) => {
    setPreference('sound', sound);
    if (sound !== 'system' && !(await playNotificationSound(sound, soundVolumeDraft))) {
      toast.error(t('settings.notifications.soundPlaybackFailed'));
    }
  };

  return (
    <SettingsSectionPanel
      id="notifications-system-permission"
      notice={
        <NotificationPermissionNotice
          presentation={permissionPresentation}
          checking={checking}
          onRequest={() => void requestNotificationPermission()}
          onOpenSettings={openNotificationSettings}
          onRefresh={() => void refreshStatus()}
        />
      }
    >
      <SettingsRow
        id="notifications-timing"
        label={t('settings.notifications.timing')}
        description={t('settings.notifications.timingDescription')}
      >
        <Select
          className="w-full sm:w-48"
          value={preferences.timing}
          onValueChange={(value) => setPreference('timing', value as NotificationTiming)}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.notifications.timing')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="w-full settings-ui-font-size">
            <SelectGroup>
              {(['never', 'when-unfocused', 'always'] as const).map((timing) => (
                <SelectItem key={timing} value={timing}>
                  {t(`settings.notifications.${timing}`)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      <SettingsRow
        id="notifications-sound"
        label={t('settings.notifications.sound')}
        description={t('settings.notifications.soundDescription')}
      >
        <Select
          className="w-full sm:w-72"
          value={preferences.sound}
          disabled={disabled}
          onValueChange={(value) => void selectNotificationSound(value as NotificationSoundId)}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.notifications.sound')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="w-full settings-ui-font-size">
            <SelectGroup>
              <SelectItem value="system">{t('settings.notifications.systemSound')}</SelectItem>
              {NOTIFICATION_SOUND_OPTIONS.map((sound) => (
                <SelectItem key={sound.id} value={sound.id}>
                  {sound.title}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      {preferences.sound !== 'system' ? (
        <SettingsRow
          id="notifications-sound-volume"
          label={t('settings.notifications.soundVolume')}
          description={t('settings.notifications.soundVolumeDescription')}
        >
          <div className="flex w-full items-center gap-3 sm:w-96">
            <Slider
              value={[soundVolumeDraft]}
              min={0}
              max={100}
              step={1}
              disabled={disabled}
              onValueChange={([value]) => setSoundVolumeDraft(value)}
              onValueCommit={([value]) => setPreference('soundVolume', value)}
              aria-label={t('settings.notifications.soundVolume')}
            />
            <span className="w-10 shrink-0 text-right font-mono text-muted-foreground tabular-nums">
              {soundVolumeDraft}%
            </span>
          </div>
        </SettingsRow>
      ) : null}
      <SettingsRow
        id="notifications-permission"
        label={t('settings.notifications.permission')}
        description={t('settings.notifications.permissionDescription')}
      >
        <Switch
          checked={preferences.permissionEnabled}
          disabled={disabled}
          onCheckedChange={(value) => setPreference('permissionEnabled', value)}
          aria-label={t('settings.notifications.permission')}
        />
      </SettingsRow>
      <SettingsRow
        id="notifications-question"
        label={t('settings.notifications.question')}
        description={t('settings.notifications.questionDescription')}
      >
        <Switch
          checked={preferences.questionEnabled}
          disabled={disabled}
          onCheckedChange={(value) => setPreference('questionEnabled', value)}
          aria-label={t('settings.notifications.question')}
        />
      </SettingsRow>
    </SettingsSectionPanel>
  );
}

/** Renders the actionable permission state without showing a redundant authorized row. */
function NotificationPermissionNotice({
  presentation,
  checking,
  onRequest,
  onOpenSettings,
  onRefresh,
}: {
  presentation: NotificationPermissionPresentation;
  checking: boolean;
  onRequest: () => void;
  onOpenSettings: () => void;
  onRefresh: () => void;
}) {
  const { t } = useTranslation();
  if (!['request', 'blocked', 'unknown'].includes(presentation)) return null;
  const blocked = presentation === 'blocked';
  const request = presentation === 'request';
  const titleKey = request ? 'requestTitle' : blocked ? 'blockedTitle' : 'unknownTitle';
  const descriptionKey = request
    ? 'requestDescription'
    : blocked
      ? 'blockedDescription'
      : 'unknownDescription';
  const action = request ? onRequest : blocked ? onOpenSettings : onRefresh;
  return (
    <Alert
      variant={blocked ? 'warning' : 'default'}
      className="rounded-2xl px-4 py-3.5 sm:min-h-20 sm:pr-52"
    >
      <HugeiconsIcon icon={blocked ? AlertCircleIcon : InformationCircleIcon} />
      <AlertTitle>{t(`notifications.permissionAlert.${titleKey}`)}</AlertTitle>
      <AlertDescription>{t(`notifications.permissionAlert.${descriptionKey}`)}</AlertDescription>
      <AlertAction className="static col-span-full mt-2 justify-self-start sm:absolute sm:top-1/2 sm:right-4 sm:col-span-1 sm:mt-0 sm:-translate-y-1/2 sm:justify-self-auto">
        <Button
          type="button"
          size="sm"
          variant={blocked ? 'default' : 'outline'}
          disabled={checking}
          onClick={action}
        >
          {blocked ? <HugeiconsIcon icon={Settings02Icon} data-icon="inline-start" /> : null}
          {t(
            request
              ? 'notifications.requestPermission'
              : blocked
                ? 'notifications.openSystemSettings'
                : 'notifications.checkAgain',
          )}
        </Button>
      </AlertAction>
    </Alert>
  );
}

/** Applies the selected appearance immediately through the shared preference store. */
function AppearanceSettings() {
  const { t } = useTranslation();
  const {
    theme,
    pointerCursorEnabled,
    uiFontFamilies,
    codeFontFamilies,
    setUiFontFamilies,
    setCodeFontFamilies,
    uiFontSize,
    codeFontSize,
    setTheme,
    setPointerCursorEnabled,
    setUiFontSize,
    setCodeFontSize,
  } = useAppStore(
    useShallow((state) => ({
      theme: state.theme,
      pointerCursorEnabled: state.pointerCursorEnabled,
      uiFontFamilies: state.uiFontFamilies,
      codeFontFamilies: state.codeFontFamilies,
      setUiFontFamilies: state.setUiFontFamilies,
      setCodeFontFamilies: state.setCodeFontFamilies,
      uiFontSize: state.uiFontSize,
      codeFontSize: state.codeFontSize,
      setTheme: state.setTheme,
      setPointerCursorEnabled: state.setPointerCursorEnabled,
      setUiFontSize: state.setUiFontSize,
      setCodeFontSize: state.setCodeFontSize,
    })),
  );

  return (
    <>
      <SettingsSectionPanel title={t('settings.appearanceGroups.theme')}>
        <SettingsRow
          id="appearance-theme"
          label={t('settings.theme.title')}
          description={t('settings.theme.description')}
        >
          <Select
            className="w-full sm:w-40"
            value={theme}
            onValueChange={(value) => setTheme(value as Theme)}
          >
            <SelectTrigger className="w-full" aria-label={t('settings.theme.title')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent className="w-full settings-ui-font-size">
              <SelectGroup>
                {THEMES.map((value) => (
                  <SelectItem key={value} value={value}>
                    {t(`settings.theme.${value}`)}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </SettingsRow>
        <ColorThemeSettings />
      </SettingsSectionPanel>
      <SettingsSectionPanel title={t('settings.appearanceGroups.fonts')}>
        <SettingsRow
          id="appearance-ui-font"
          label={t('settings.uiFont.title')}
          description={t('settings.uiFont.description')}
        >
          <FontFamilyInput
            families={uiFontFamilies}
            defaultFontFamily={DEFAULT_UI_FONT_FAMILY}
            label={t('settings.uiFont.title')}
            onChange={setUiFontFamilies}
          />
        </SettingsRow>
        <SettingsRow
          id="appearance-ui-font-size"
          label={t('settings.uiFontSize.title')}
          description={t('settings.uiFontSize.description')}
        >
          <FontSizeInput
            value={uiFontSize}
            minimum={MIN_UI_FONT_SIZE}
            maximum={MAX_UI_FONT_SIZE}
            label={t('settings.uiFontSize.title')}
            onChange={setUiFontSize}
          />
        </SettingsRow>
        <SettingsRow
          id="appearance-code-font"
          label={t('settings.codeFont.title')}
          description={t('settings.codeFont.description')}
        >
          <FontFamilyInput
            families={codeFontFamilies}
            defaultFontFamily={DEFAULT_CODE_FONT_FAMILY}
            label={t('settings.codeFont.title')}
            onChange={setCodeFontFamilies}
          />
        </SettingsRow>
        <SettingsRow
          id="appearance-code-font-size"
          label={t('settings.codeFontSize.title')}
          description={t('settings.codeFontSize.description')}
        >
          <FontSizeInput
            value={codeFontSize}
            minimum={MIN_CODE_FONT_SIZE}
            maximum={MAX_CODE_FONT_SIZE}
            label={t('settings.codeFontSize.title')}
            onChange={setCodeFontSize}
          />
        </SettingsRow>
      </SettingsSectionPanel>
      <SettingsSectionPanel title={t('settings.appearanceGroups.other')}>
        <SettingsRow
          id="appearance-pointer-cursor"
          label={t('settings.pointerCursor.title')}
          description={t('settings.pointerCursor.description')}
        >
          <Switch
            checked={pointerCursorEnabled}
            onCheckedChange={setPointerCursorEnabled}
            aria-label={t('settings.pointerCursor.title')}
          />
        </SettingsRow>
      </SettingsSectionPanel>
    </>
  );
}

/** Configures Git diff defaults and application-wide commit-message generation. */
function GitSourceControlSettings() {
  const { t } = useTranslation();
  const {
    defaultDiffLayout,
    entries,
    applicationSettings,
    setDefaultDiffLayout,
    updateApplicationSettings,
  } = useAppStore(
    useShallow((state) => ({
      defaultDiffLayout: state.defaultDiffLayout,
      entries: state.providerEntries,
      applicationSettings: state.providerApplicationSettings,
      setDefaultDiffLayout: state.setDefaultDiffLayout,
      updateApplicationSettings: state.updateProviderApplicationSettings,
    })),
  );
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
    <SettingsSectionPanel>
      <SettingsRow
        id="git-source-control-default-layout"
        label={t('settings.gitSourceControl.defaultDiffLayoutTitle')}
        description={t('settings.gitSourceControl.defaultDiffLayoutDescription')}
      >
        <Select
          className="w-full sm:w-44"
          value={defaultDiffLayout}
          onValueChange={(value) => setDefaultDiffLayout(value as DiffLayoutPreference)}
        >
          <SelectTrigger
            className="w-full"
            aria-label={t('settings.gitSourceControl.defaultDiffLayoutTitle')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="w-full settings-ui-font-size">
            <SelectGroup>
              {DIFF_LAYOUTS.map((layout) => (
                <SelectItem
                  key={layout}
                  value={layout}
                  textValue={t(`settings.gitSourceControl.${layout}`)}
                  label={
                    <>
                      <HugeiconsIcon
                        icon={DIFF_LAYOUT_ICONS[layout]}
                        className="size-4 shrink-0"
                        strokeWidth={1.7}
                        aria-hidden="true"
                      />
                      {t(`settings.gitSourceControl.${layout}`)}
                    </>
                  }
                >
                  <HugeiconsIcon
                    icon={DIFF_LAYOUT_ICONS[layout]}
                    className="size-4 shrink-0"
                    strokeWidth={1.7}
                    aria-hidden="true"
                  />
                  {t(`settings.gitSourceControl.${layout}`)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      <SettingsRow
        id="git-source-control-commit-message-model"
        label={t('settings.gitSourceControl.commitMessageModel')}
        description={t('settings.gitSourceControl.commitMessageModelDescription')}
      >
        <ProviderModelEffortPicker
          entries={entries}
          value={applicationSettings?.commitMessageModel ?? null}
          ariaLabel={t('settings.gitSourceControl.commitMessageModel')}
          disabled={!applicationSettings || selectableModelCount === 0}
          presentation="settings"
          onSelectModel={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectEffort={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectFastMode={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectAuto={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
          onSelectVariant={(commitMessageModel) =>
            void updateApplicationSettings({ commitMessageModel })
          }
        />
      </SettingsRow>
      {applicationSettings ? (
        <AutoSaveTextareaRow
          id="git-source-control-commit-message-prompt"
          label={t('settings.gitSourceControl.commitMessagePrompt')}
          description={t('settings.gitSourceControl.commitMessagePromptDescription')}
          value={applicationSettings.commitMessagePrompt}
          maxLength={MAX_COMMIT_MESSAGE_PROMPT_LENGTH}
          rows={4}
          stacked
          className="h-[calc(4lh+1rem+2px)] min-h-[calc(4lh+1rem+2px)] max-h-[calc(6lh+1rem+2px)] w-full resize-y overflow-y-auto sm:w-full"
          onCommit={async (commitMessagePrompt) => {
            await updateApplicationSettings({ commitMessagePrompt });
          }}
        />
      ) : null}
    </SettingsSectionPanel>
  );
}

interface FontSizeInputProps {
  value: number;
  minimum: number;
  maximum: number;
  label: string;
  onChange(value: number): void;
}

/** Edits one live integer preference while allowing a temporary empty draft. */
function FontSizeInput({ value, minimum, maximum, label, onChange }: FontSizeInputProps) {
  const [draft, setDraft] = useState(String(value));

  useEffect(() => setDraft(String(value)), [value]);

  /** Commits the draft or restores the active preference when it is not numeric. */
  const commit = () => {
    if (draft.trim() === '') {
      setDraft(String(value));
      return;
    }
    const parsed = Number(draft);
    if (!Number.isFinite(parsed)) {
      setDraft(String(value));
      return;
    }
    const next = clampFontSize(parsed, minimum, maximum);
    setDraft(String(next));
    onChange(next);
  };

  return (
    <div className="flex items-center gap-3">
      <Input
        className="w-24 text-left tabular-nums"
        type="number"
        min={minimum}
        max={maximum}
        step={1}
        inputMode="numeric"
        aria-label={label}
        value={draft}
        onBlur={commit}
        onChange={(event) => {
          const nextDraft = event.target.value;
          setDraft(nextDraft);
          const parsed = Number(nextDraft);
          if (
            nextDraft !== '' &&
            Number.isInteger(parsed) &&
            parsed >= minimum &&
            parsed <= maximum
          )
            onChange(parsed);
        }}
        onKeyDown={(event) => {
          if (event.key === 'Enter') {
            event.preventDefault();
            commit();
            event.currentTarget.blur();
          } else if (event.key === 'Escape') {
            event.preventDefault();
            setDraft(String(value));
          }
        }}
      />
      <span className="w-5 text-muted-foreground">px</span>
    </div>
  );
}

/** Coordinates update preferences and Provider instance management. */
function ProviderSettings() {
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
    void window.hearth.providers
      .listSkills()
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
                  'scroll-mt-24 block w-full border-t border-border/60 px-4 py-3.5 text-left outline-none first:border-t-0 hover:bg-muted/40 focus-visible:bg-muted/40 sm:px-5',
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
                    <span className="truncate text-muted-foreground/70">
                      {skill.sourceName ?? t('settings.skills.updates.unknownSource')}
                    </span>
                    <SkillUpdateStatus skill={skill} />
                  </div>
                  {skill.description ? (
                    <p className="settings-setting-description line-clamp-2 leading-5 text-muted-foreground/80">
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
                <div className="flex size-11 shrink-0 items-center justify-center rounded-xl border bg-muted/50">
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
                className="relative ml-15 min-w-0 border-t border-border/60 pt-3"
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
            <div className="app-scrollbar min-h-0 overflow-y-auto border-t bg-muted/20 p-6">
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
    <div className="border-t border-border/60 first:border-t-0">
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
              className="min-w-0 truncate text-left font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2"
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
                  className="size-3 text-muted-foreground/50"
                  strokeWidth={1.75}
                  aria-hidden="true"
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
                    strokeWidth={1.75}
                    aria-hidden="true"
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
                strokeWidth={1.75}
                aria-hidden="true"
              />
              <span>{t(statusPresentation.labelKey)}</span>
            </span>
            {showAuthMetadata && auth?.account ? (
              <>
                <span className="h-3.5 w-px shrink-0 bg-border" aria-hidden="true" />
                <span className="inline-flex min-w-0 items-center gap-1.5 text-muted-foreground/80">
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
                <span className="min-w-0 text-muted-foreground/80 wrap-anywhere">{auth.label}</span>
              </>
            ) : null}
            {statusDetail ? (
              <>
                <span className="h-3.5 w-px shrink-0 bg-border" aria-hidden="true" />
                <span className="min-w-0 text-muted-foreground/80 wrap-anywhere">
                  {statusDetail}
                </span>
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
        <div className="relative border-t border-border/60 bg-muted/25 px-4 py-2 before:pointer-events-none before:absolute before:inset-x-0 before:top-0 before:h-2 before:bg-linear-to-b before:from-border/40 before:to-transparent before:content-[''] after:pointer-events-none after:absolute after:inset-x-0 after:bottom-0 after:h-2 after:bg-linear-to-t after:from-border/40 after:to-transparent after:content-[''] motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1 motion-safe:duration-200 sm:px-6">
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
          <ProviderSpecificFields entry={entry} commit={commit} />
          <EnvironmentBindingsEditor entry={entry} commit={commit} />
          <ProviderModelList entry={entry} />
          {maintenanceAction === 'update' &&
          maintenanceMethod &&
          !maintenanceMethod.direct &&
          maintenanceMethod.commandPreview ? (
            <div className="border-t border-border/60 p-4 sm:px-5">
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
            <div className="border-t border-border/60 p-4 sm:px-5">
              <Alert variant="destructive">
                <AlertDescription>{saveError}</AlertDescription>
              </Alert>
            </div>
          ) : null}
          {!entry.isDefault ? (
            <div className="flex items-center justify-end border-t border-border/60 px-4 py-3 sm:px-5">
              <AlertDialog>
                <AlertDialogTrigger asChild>
                  <Button variant="destructive" size="xs">
                    <HugeiconsIcon icon={Delete01Icon} data-icon="inline-start" />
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
              strokeWidth={1.75}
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
              <HugeiconsIcon icon={Delete01Icon} />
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

function AutoSaveInputRow({
  id,
  label,
  description,
  value,
  placeholder,
  required,
  validate,
  onCommit,
}: {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  value: string;
  placeholder?: string;
  required?: boolean;
  validate?(value: string): boolean;
  onCommit(value: string): Promise<void>;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(value);
  const valid = (!required || Boolean(draft.trim())) && (validate?.(draft.trim()) ?? true);
  useEffect(() => setDraft(value), [value]);
  const save = () => {
    const next = draft.trim();
    if (valid && next !== value) void onCommit(next).catch(() => undefined);
  };
  const keyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      save();
      event.currentTarget.blur();
    }
    if (event.key === 'Escape') {
      event.preventDefault();
      setDraft(value);
      event.currentTarget.blur();
    }
  };
  return (
    <SettingsRow id={id} label={label} description={description}>
      <Field className="w-full sm:w-72" data-invalid={!valid || undefined}>
        <FieldLabel className="sr-only" htmlFor={`${id}-input`}>
          {label}
        </FieldLabel>
        <Input
          id={`${id}-input`}
          value={draft}
          placeholder={placeholder}
          aria-invalid={!valid || undefined}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={save}
          onKeyDown={keyDown}
        />
        {!valid ? <FieldError>{t('settings.providers.invalidValue')}</FieldError> : null}
      </Field>
    </SettingsRow>
  );
}

function AutoSaveTextareaRow({
  id,
  label,
  description,
  value,
  placeholder,
  maxLength,
  rows,
  stacked = false,
  className,
  onCommit,
}: {
  id: string;
  label: ReactNode;
  description?: ReactNode;
  value: string;
  placeholder?: string;
  maxLength?: number;
  rows?: number;
  stacked?: boolean;
  className?: string;
  onCommit(value: string): Promise<void>;
}) {
  const [draft, setDraft] = useState(value);
  useEffect(() => setDraft(value), [value]);
  return (
    <SettingsRow id={id} label={label} description={description} stacked={stacked}>
      <Textarea
        className={cn('min-h-20 w-full resize-y sm:w-72', className)}
        value={draft}
        placeholder={placeholder}
        maxLength={maxLength}
        rows={rows}
        aria-labelledby={`${id}-label`}
        onChange={(event) => setDraft(event.target.value)}
        onBlur={() => {
          if (draft !== value) void onCommit(draft).catch(() => undefined);
        }}
        onKeyDown={(event) => {
          if (event.key === 'Escape') {
            setDraft(value);
            event.currentTarget.blur();
          }
        }}
      />
    </SettingsRow>
  );
}

/** Builds the localized, cross-section index used by Settings search. */
function buildSettingsSearchItems(
  t: TFunction,
  entries: readonly ProviderSettingsEntry[],
  externalApplications: readonly AvailableExternalApplication[],
  skills: readonly DiscoveredProviderSkill[],
): SettingsSearchItem[] {
  const sectionLabel = (section: SettingsSection) => t(`settings.sections.${section}`);
  const items: SettingsSearchItem[] = [
    {
      id: 'mcp-overview',
      section: 'mcp',
      sectionLabel: sectionLabel('mcp'),
      label: 'MCP',
      description: t('settings.mcp.description'),
      keywords: [
        'mcp',
        'model context protocol',
        'stdio',
        'http',
        'Codex',
        'Claude',
        'OpenCode',
        'Pi',
      ],
    },
    {
      id: 'archived-chats',
      section: 'archived-chats',
      sectionLabel: sectionLabel('archived-chats'),
      label: t('settings.archive.title'),
      keywords: ['archive', t('settings.archive.restore')],
    },
    {
      id: 'skills-overview',
      section: 'skills',
      sectionLabel: sectionLabel('skills'),
      label: t('settings.skills.title'),
      description: t('settings.skills.description'),
      keywords: ['skills', 'agent skills'],
    },
    {
      id: 'general-language',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.language.title'),
      description: t('settings.language.description'),
      keywords: LANGUAGES.map((language) => language.label),
    },
    {
      id: 'general-auto-save',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.autoSave.title'),
      description: t('settings.autoSave.description'),
      keywords: [
        'auto save',
        'autosave',
        'editor',
        'diff',
        t('settings.autoSave.after-delay'),
        t('settings.autoSave.on-focus-change'),
        t('settings.autoSave.on-window-change'),
      ],
    },
    {
      id: 'general-auto-save-delay',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.autoSave.delayTitle'),
      description: t('settings.autoSave.delayDescription'),
      keywords: ['delay', 'milliseconds', 'ms'],
    },
    {
      id: 'notifications-system-permission',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('notifications.systemPermission'),
      description: t('notifications.systemPermissionDescription'),
      keywords: ['notification', 'system', 'permission'],
    },
    {
      id: 'notifications-timing',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.timing'),
      description: t('settings.notifications.timingDescription'),
      keywords: ['notification', 'focus', t('settings.notifications.when-unfocused')],
    },
    {
      id: 'notifications-sound',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.sound'),
      description: t('settings.notifications.soundDescription'),
      keywords: [
        'notification',
        'sound',
        'audio',
        'volume',
        t('settings.notifications.soundVolume'),
        ...NOTIFICATION_SOUND_OPTIONS.map(({ title }) => title),
      ],
    },
    {
      id: 'notifications-permission',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.permission'),
      description: t('settings.notifications.permissionDescription'),
      keywords: ['agent', 'permission'],
    },
    {
      id: 'notifications-question',
      section: 'notifications',
      sectionLabel: sectionLabel('notifications'),
      label: t('settings.notifications.question'),
      description: t('settings.notifications.questionDescription'),
      keywords: ['agent', 'question', 'input'],
    },
    {
      id: 'general-default-open-application',
      section: 'general',
      sectionLabel: sectionLabel('general'),
      label: t('settings.defaultOpenApplication.title'),
      description: t('settings.defaultOpenApplication.description'),
      keywords: externalApplications.map(({ label }) => label),
    },
    {
      id: 'appearance-theme',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.theme.title'),
      description: t('settings.theme.description'),
      keywords: THEMES.map((theme) => t(`settings.theme.${theme}`)),
    },
    ...(['theme', 'accent', 'background', 'foreground'] as const).map((field) => ({
      id: field === 'theme' ? 'appearance-color-theme' : `appearance-color-${field}`,
      section: 'appearance' as const,
      sectionLabel: sectionLabel('appearance'),
      label: t(`settings.colors.${field}`),
      description:
        field === 'accent'
          ? t('settings.colors.editing', { mode: t('settings.theme.light') })
          : t(`settings.colors.${field}Description`),
      keywords: field === 'theme' ? COLOR_THEMES.map((theme) => theme.name) : ['HEX'],
    })),
    {
      id: 'appearance-ui-font',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.uiFont.title'),
      description: t('settings.uiFont.description'),
      keywords: ['font', 'family', 'ui', 'system'],
    },
    {
      id: 'appearance-ui-font-size',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.uiFontSize.title'),
      description: t('settings.uiFontSize.description'),
      keywords: ['font', 'size', 'px'],
    },
    {
      id: 'appearance-pointer-cursor',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.pointerCursor.title'),
      description: t('settings.pointerCursor.description'),
      keywords: ['pointer', 'cursor'],
    },
    {
      id: 'appearance-code-font',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.codeFont.title'),
      description: t('settings.codeFont.description'),
      keywords: ['font', 'family', 'code', 'editor', 'terminal', 'system'],
    },
    {
      id: 'appearance-code-font-size',
      section: 'appearance',
      sectionLabel: sectionLabel('appearance'),
      label: t('settings.codeFontSize.title'),
      description: t('settings.codeFontSize.description'),
      keywords: ['font', 'size', 'code', 'editor', 'terminal', 'px'],
    },
    {
      id: 'ssh-targets',
      section: 'ssh',
      sectionLabel: sectionLabel('ssh'),
      label: t('ssh.targets'),
      description: t('ssh.description'),
      keywords: ['ssh', 'remote', 'host', 'worktree', '远程', '主机'],
    },
    {
      id: 'git-source-control-default-layout',
      section: 'git-source-control',
      sectionLabel: sectionLabel('git-source-control'),
      label: t('settings.gitSourceControl.defaultDiffLayoutTitle'),
      description: t('settings.gitSourceControl.defaultDiffLayoutDescription'),
      keywords: [
        'git',
        'source control',
        'diff',
        t('settings.groups.workflow'),
        ...DIFF_LAYOUTS.map((layout) => t(`settings.gitSourceControl.${layout}`)),
      ],
    },
    {
      id: 'git-source-control-commit-message-model',
      section: 'git-source-control',
      sectionLabel: sectionLabel('git-source-control'),
      label: t('settings.gitSourceControl.commitMessageModel'),
      description: t('settings.gitSourceControl.commitMessageModelDescription'),
      keywords: ['agent', 'provider', 'model', 'commit', 'generation'],
    },
    {
      id: 'git-source-control-commit-message-prompt',
      section: 'git-source-control',
      sectionLabel: sectionLabel('git-source-control'),
      label: t('settings.gitSourceControl.commitMessagePrompt'),
      description: t('settings.gitSourceControl.commitMessagePromptDescription'),
      keywords: ['prompt', 'instructions', 'commit', 'generation'],
    },
    {
      id: 'provider-default-chat-model',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providers.defaultChatModel'),
      description: t('settings.providers.defaultChatModelDescription'),
      keywords: ['agent', 'provider', 'model', 'effort', 'chat'],
    },
    {
      id: 'provider-agent-status-hooks',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.agentStatusHooks.title'),
      description: t('settings.agentStatusHooks.description'),
      keywords: [
        'agent',
        'hooks',
        'status',
        'working',
        'waiting',
        'done',
        'remove',
        'restore',
        'config',
      ],
    },
    {
      id: 'provider-accounts',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providerAccounts.title'),
      description: t('settings.providerAccounts.description'),
      keywords: ['agent', 'provider', 'account', 'login', 'switch', 'codex', 'claude'],
    },
    {
      id: 'provider-update-checks',
      section: 'providers',
      sectionLabel: sectionLabel('providers'),
      label: t('settings.providers.updateChecks'),
      description: t('settings.providers.updateChecksDescription'),
      keywords: ['update', 'version', 'provider'],
    },
  ];
  for (const skill of skills) {
    items.push({
      id: `skill-${skill.id}`,
      section: 'skills',
      sectionLabel: sectionLabel('skills'),
      label: skill.name,
      description: skill.description,
      keywords: [
        skill.scope,
        skill.sourceName ?? '',
        ...skill.providers.map(({ displayName }) => displayName),
      ],
    });
  }

  for (const entry of entries) {
    const idPrefix = `provider-${entry.config.instanceId}`;
    const shared = {
      section: 'providers' as const,
      sectionLabel: `${sectionLabel('providers')} · ${entry.config.displayName}`,
      keywords: [entry.config.displayName, entry.config.kind],
    };
    items.push(
      {
        ...shared,
        id: `${idPrefix}-status`,
        label: t('settings.providers.availability'),
        description: t(getProviderStatusPresentation(entry).labelKey),
      },
      {
        ...shared,
        id: `${idPrefix}-binary`,
        label: t('settings.providers.binaryPath'),
        description: t('settings.providers.binaryPathDescription'),
      },
      {
        ...shared,
        id: `${idPrefix}-models`,
        label: t('settings.providers.models'),
        keywords: ['model'],
      },
    );

    for (const optionalField of providerSearchFields(entry.config.kind)) {
      items.push({
        ...shared,
        id: `${idPrefix}-${optionalField}`,
        label: t(`settings.providers.${optionalField}`),
        description:
          optionalField === 'serverUrl' ? t('settings.providers.serverUrlDescription') : undefined,
      });
    }
  }

  return items;
}

type ProviderSearchField =
  'homePath' | 'shadowHomePath' | 'launchArgs' | 'serverUrl' | 'agentDir' | 'environment';

function providerSearchFields(kind: ProviderKind): ProviderSearchField[] {
  if (kind === 'codex') return ['homePath', 'shadowHomePath', 'environment'];
  if (kind === 'claude') return ['homePath', 'launchArgs', 'environment'];
  if (kind === 'opencode') return ['serverUrl', 'environment'];
  return ['agentDir', 'environment'];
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
