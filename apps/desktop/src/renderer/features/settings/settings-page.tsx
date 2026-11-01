import { type ProviderSkillInventory } from '@hearth/contracts';
import { SidebarInset, SidebarProvider } from '@hearth/ui/components/sidebar';
import {
  lazy,
  Suspense,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { SettingsPageHeader } from './settings-section';

import { useAppStore } from '../../store/app-store';
import { filterSettingsSearchItems, type SettingsSearchItem } from './settings-search';
import { buildSettingsSearchItems } from './settings-search-items';
import {
  readSettingsScrollTop,
  readSettingsSearchQuery,
  writeSettingsScrollTop,
  writeSettingsSearchQuery,
} from './settings-session-state';
import { SettingsSidebar } from './settings-sidebar';

import { loadSettingsSkillInventory } from './settings-skill-inventory';
import { userErrorMessage } from '../../user-error-message';

const ShortcutSettings = lazy(() =>
  import('../shortcuts/shortcut-settings').then((module) => ({ default: module.ShortcutSettings })),
);
const ArchivedChatsSettings = lazy(() =>
  import('./archived-chats-settings').then((module) => ({ default: module.ArchivedChatsSettings })),
);
const McpSettings = lazy(() =>
  import('./mcp-settings').then((module) => ({ default: module.McpSettings })),
);
const SshSettings = lazy(() =>
  import('./ssh-settings').then((module) => ({ default: module.SshSettings })),
);
const AppearanceSettings = lazy(() =>
  import('./appearance-settings').then((module) => ({ default: module.AppearanceSettings })),
);
const GeneralSettings = lazy(() =>
  import('./general-settings').then((module) => ({ default: module.GeneralSettings })),
);
const GitSourceControlSettings = lazy(() =>
  import('./git-source-control-settings').then((module) => ({
    default: module.GitSourceControlSettings,
  })),
);
const NotificationSettings = lazy(() =>
  import('./notification-settings').then((module) => ({ default: module.NotificationSettings })),
);
const ProviderSettings = lazy(() =>
  import('./provider-settings').then((module) => ({ default: module.ProviderSettings })),
);
const PluginsSettings = lazy(() =>
  import('./plugins-settings').then((module) => ({ default: module.PluginsSettings })),
);
const SkillsSettings = lazy(() =>
  import('./skills-settings').then((module) => ({ default: module.SkillsSettings })),
);

/** Restores scroll and reveals search targets only after the lazy section has committed. */
function SettingsSectionContent({
  section,
  mainRef,
  reveal,
  onReady,
  children,
}: {
  section: string;
  mainRef: RefObject<HTMLElement | null>;
  reveal: SettingsSearchItem | null;
  onReady?: () => void;
  children: ReactNode;
}) {
  useLayoutEffect(() => {
    onReady?.();
  }, [onReady]);
  useLayoutEffect(() => {
    const main = mainRef.current;
    main?.scrollTo({ top: readSettingsScrollTop(section) });
    return () => writeSettingsScrollTop(section, main?.scrollTop ?? 0);
  }, [mainRef, section]);
  useEffect(() => {
    if (!reveal || reveal.section !== section) return;
    window.dispatchEvent(new CustomEvent('hearth:settings:reveal', { detail: reveal.id }));
    const frame = requestAnimationFrame(() => {
      const target = document.getElementById(reveal.id);
      target?.scrollIntoView({ behavior: 'smooth', block: 'center' });
      target?.focus({ preventScroll: true });
    });
    return () => cancelAnimationFrame(frame);
  }, [reveal, section]);
  return <>{children}</>;
}

/** Renders Settings with fixed navigation and state-driven section content. */
export function SettingsPage({ onReady }: { onReady?: () => void }) {
  const { t } = useTranslation();
  const [query, setQueryState] = useState(readSettingsSearchQuery);
  const deferredQuery = useDeferredValue(query);
  const searchRequested = Boolean(deferredQuery.trim());
  const [searchError, setSearchError] = useState<string>();
  const [reveal, setReveal] = useState<SettingsSearchItem | null>(null);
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
    () =>
      searchRequested
        ? buildSettingsSearchItems(
            t,
            entries,
            externalApplications,
            skillInventory?.skills ?? [],
            window.hearth.getPlatform(),
          )
        : [],
    [entries, externalApplications, skillInventory, t, searchRequested],
  );
  const searchResults = useMemo(
    () => filterSettingsSearchItems(searchItems, deferredQuery),
    [deferredQuery, searchItems],
  );
  useEffect(() => {
    if (!searchRequested || skillInventory) return;
    let active = true;
    setSearchError(undefined);
    // Skill discovery is optional for the first paint and starts only when search is used.
    const idle = window.requestIdleCallback(
      () => {
        void loadSettingsSkillInventory()
          .then((inventory) => {
            if (active) setSkillInventory(inventory);
          })
          .catch((error) => {
            if (active) setSearchError(userErrorMessage(error, 'userErrors.settings'));
          });
      },
      { timeout: 1_000 },
    );
    return () => {
      active = false;
      window.cancelIdleCallback(idle);
    };
  }, [searchRequested, skillInventory]);

  const openSearchResult = (item: SettingsSearchItem) => {
    setReveal({ ...item });
    setSection(item.section);
    setQuery('');
  };

  return (
    <SidebarProvider
      className="settings-ui-font-size h-svh min-h-0 bg-canvas"
      style={{ '--sidebar-width': '16rem' } as React.CSSProperties}
      open
      onOpenChange={() => undefined}
    >
      <SettingsSidebar
        activeSection={section}
        query={query}
        results={searchResults}
        searchLoading={searchRequested && !skillInventory && !searchError}
        searchError={searchError}
        onBack={closeSettings}
        onQueryChange={setQuery}
        onSectionChange={(nextSection) => {
          setQuery('');
          setReveal(null);
          setSection(nextSection);
        }}
        onResultSelect={openSearchResult}
      />

      <div className="relative flex h-full min-h-0 min-w-0 flex-1 bg-canvas md:py-2 md:pr-2">
        <SidebarInset className="z-10 flex h-full min-h-0 flex-col overflow-hidden md:rounded-panel md:shadow-panel">
          <div data-window-header-spacer className="window-drag-region h-13 shrink-0" />

          <main
            ref={mainRef}
            className="app-scrollbar min-h-0 flex-1 overflow-y-auto p-6 pb-20 sm:p-8 sm:pb-20"
          >
            <div
              className={`mx-auto flex w-full flex-col gap-8 ${section === 'plugins' ? 'max-w-5xl' : 'max-w-3xl'}`}
            >
              {['general', 'notifications', 'appearance', 'git-source-control'].includes(
                section,
              ) ? (
                <SettingsPageHeader title={t(`settings.sections.${section}`)} />
              ) : null}
              <Suspense key={section} fallback={null}>
                <SettingsSectionContent
                  section={section}
                  mainRef={mainRef}
                  reveal={reveal}
                  onReady={onReady}
                >
                  {section === 'archived-chats' ? <ArchivedChatsSettings /> : null}
                  {section === 'shortcuts' ? <ShortcutSettings /> : null}
                  {section === 'general' ? <GeneralSettings /> : null}
                  {section === 'notifications' ? <NotificationSettings /> : null}
                  {section === 'appearance' ? <AppearanceSettings /> : null}
                  {section === 'git-source-control' ? <GitSourceControlSettings /> : null}
                  {section === 'ssh' ? <SshSettings /> : null}
                  {section === 'providers' ? <ProviderSettings /> : null}
                  {section === 'plugins' ? <PluginsSettings /> : null}
                  {section === 'mcp' ? <McpSettings entries={entries} /> : null}
                  {section === 'skills' ? (
                    <SkillsSettings
                      inventory={skillInventory}
                      onInventoryChange={setSkillInventory}
                    />
                  ) : null}
                </SettingsSectionContent>
              </Suspense>
            </div>
          </main>
        </SidebarInset>
      </div>
    </SidebarProvider>
  );
}
