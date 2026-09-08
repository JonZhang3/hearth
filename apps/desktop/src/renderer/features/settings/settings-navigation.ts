import type { SettingsSection } from '../../store/app-store';

export interface SettingsNavigationGroup {
  readonly labelKey: 'settings.groups.general' | 'settings.groups.workflow' | 'settings.groups.aiCapabilities';
  readonly sections: readonly SettingsSection[];
}

/** Defines the visible Settings hierarchy without exposing unfinished destinations. */
export const SETTINGS_NAVIGATION_GROUPS: readonly SettingsNavigationGroup[] = [
  {
    labelKey: 'settings.groups.general',
    sections: ['general', 'notifications', 'appearance'],
  },
  {
    labelKey: 'settings.groups.workflow',
    sections: ['git-source-control'],
  },
  {
    labelKey: 'settings.groups.aiCapabilities',
    sections: ['providers'],
  },
];
