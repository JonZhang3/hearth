import { Button } from '@hearth/ui/components/button';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  Sidebar,
  SidebarContent,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from '@hearth/ui/components/sidebar';
import {
  Archive02Icon,
  ArrowLeft01Icon,
  BookOpen02Icon,
  BotIcon,
  GitCompareArrowsIcon,
  KeyboardIcon,
  McpServerIcon,
  Notification01Icon,
  PaintBoardIcon,
  PuzzleIcon,
  Search01Icon,
  ServerStack01Icon,
  Settings02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useTranslation } from 'react-i18next';

import { type SettingsSection } from '../../store/app-store';
import { SETTINGS_NAVIGATION_GROUPS } from './settings-navigation';
import { type SettingsSearchItem } from './settings-search';

type SettingsIcon = typeof Settings02Icon;

const SECTIONS: ReadonlyArray<{ id: SettingsSection; icon: SettingsIcon }> = [
  { id: 'general', icon: Settings02Icon },
  { id: 'notifications', icon: Notification01Icon },
  { id: 'appearance', icon: PaintBoardIcon },
  { id: 'shortcuts', icon: KeyboardIcon },
  { id: 'git-source-control', icon: GitCompareArrowsIcon },
  { id: 'ssh', icon: ServerStack01Icon },
  { id: 'providers', icon: BotIcon },
  { id: 'plugins', icon: PuzzleIcon },
  { id: 'skills', icon: BookOpen02Icon },
  { id: 'mcp', icon: McpServerIcon },
  { id: 'archived-chats', icon: Archive02Icon },
];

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
export function SettingsSidebar({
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
