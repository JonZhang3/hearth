import { type ProviderSkillInventory } from '@hearth/contracts';
import { SidebarInset, SidebarProvider } from '@hearth/ui/components/sidebar';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useShallow } from 'zustand/react/shallow';
import { ShortcutSettings } from '../shortcuts/shortcut-settings';
import { ArchivedChatsSettings } from './archived-chats-settings';
import { McpSettings } from './mcp-settings';
import { SettingsPageHeader } from './settings-section';
import { SshSettings } from './ssh-settings';

import { useAppStore } from '../../store/app-store';
import { AppearanceSettings } from './appearance-settings';
import { GeneralSettings } from './general-settings';
import { GitSourceControlSettings } from './git-source-control-settings';
import { NotificationSettings } from './notification-settings';
import { ProviderSettings } from './provider-settings';
import { filterSettingsSearchItems, type SettingsSearchItem } from './settings-search';
import { buildSettingsSearchItems } from './settings-search-items';
import {
  readSettingsScrollTop,
  readSettingsSearchQuery,
  writeSettingsScrollTop,
  writeSettingsSearchQuery,
} from './settings-session-state';
import { SettingsSidebar } from './settings-sidebar';
import { PluginsSettings } from './plugins-settings';
import { SkillsSettings } from './skills-settings';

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
    () =>
      buildSettingsSearchItems(
        t,
        entries,
        externalApplications,
        skillInventory?.skills ?? [],
        window.hearth.getPlatform(),
      ),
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
      className="settings-ui-font-size h-svh min-h-0 bg-canvas"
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
                <SkillsSettings inventory={skillInventory} onInventoryChange={setSkillInventory} />
              ) : null}
            </div>
          </main>
        </SidebarInset>
      </div>
    </SidebarProvider>
  );
}
