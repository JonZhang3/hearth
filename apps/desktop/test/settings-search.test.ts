import { createInstance } from 'i18next';
import { I18NEXT_RESOURCES, SUPPORTED_LOCALES } from '../src/i18n/resources';
import { buildSettingsSearchItems } from '../src/renderer/features/settings/settings-search-items';
import { describe, expect, test } from 'bun:test';

import {
  filterSettingsSearchItems,
  type SettingsSearchItem,
} from '../src/renderer/features/settings/settings-search';

const ITEMS: readonly SettingsSearchItem[] = [
  {
    id: 'general-language',
    section: 'general',
    sectionLabel: 'General',
    label: 'Language',
    description: 'Choose the application language.',
  },
  {
    id: 'appearance-theme',
    section: 'appearance',
    sectionLabel: 'Appearance',
    label: 'Theme',
    description: 'Use light or dark mode.',
  },
  {
    id: 'appearance-pointer-cursor',
    section: 'appearance',
    sectionLabel: 'Appearance',
    label: 'Use pointer cursor',
    description: 'Switch to the pointer cursor when hovering over interactive elements.',
    keywords: ['pointer', 'cursor'],
  },
  {
    id: 'general-default-open-application',
    section: 'general',
    sectionLabel: 'General',
    label: 'Default file opening location',
    description: 'Choose the default application for opening files and folders.',
    keywords: ['Zed', 'VS Code'],
  },
  {
    id: 'git-source-control-default-layout',
    section: 'git-source-control',
    sectionLabel: 'Git & Source Control',
    label: 'Default diff layout',
    description: 'Choose the layout used by newly opened Git diffs.',
    keywords: ['Workflow', 'Side by side', 'Inline'],
  },
  {
    id: 'git-source-control-commit-message-model',
    section: 'git-source-control',
    sectionLabel: 'Git & Source Control',
    label: 'Commit-message model',
    description: 'Choose the Agent and model used to generate Git commit messages.',
  },
  {
    id: 'git-source-control-commit-message-prompt',
    section: 'git-source-control',
    sectionLabel: 'Git & Source Control',
    label: 'Commit-message prompt',
    description: 'Customize the writing instructions used for generated commit messages.',
  },
  {
    id: 'provider-alpha-binary',
    section: 'providers',
    sectionLabel: 'Providers',
    label: 'Binary path',
    keywords: ['Alpha Agent'],
  },
];

describe('Settings search', () => {
  test('matches localized labels, descriptions, and dynamic keywords', () => {
    expect(filterSettingsSearchItems(ITEMS, 'GENERAL language').map((item) => item.id)).toEqual([
      'general-language',
    ]);
    expect(filterSettingsSearchItems(ITEMS, 'dark mode').map((item) => item.id)).toEqual([
      'appearance-theme',
    ]);
    expect(filterSettingsSearchItems(ITEMS, 'pointer cursor').map((item) => item.id)).toEqual([
      'appearance-pointer-cursor',
    ]);
    expect(filterSettingsSearchItems(ITEMS, 'alpha binary').map((item) => item.id)).toEqual([
      'provider-alpha-binary',
    ]);
    expect(filterSettingsSearchItems(ITEMS, 'zed opening').map((item) => item.id)).toEqual([
      'general-default-open-application',
    ]);
    expect(filterSettingsSearchItems(ITEMS, 'workflow inline diff').map((item) => item.id)).toEqual(
      ['git-source-control-default-layout'],
    );
    expect(filterSettingsSearchItems(ITEMS, 'commit model agent').map((item) => item.id)).toEqual([
      'git-source-control-commit-message-model',
    ]);
    expect(filterSettingsSearchItems(ITEMS, 'writing prompt').map((item) => item.id)).toEqual([
      'git-source-control-commit-message-prompt',
    ]);
  });

  test('returns no results for an empty or unmatched query', () => {
    expect(filterSettingsSearchItems(ITEMS, '   ')).toEqual([]);
    expect(filterSettingsSearchItems(ITEMS, 'connections')).toEqual([]);
  });
});

test('power settings have localized search entries and stable navigation targets', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en', fallbackLng: 'en' });
  for (const locale of SUPPORTED_LOCALES) {
    await i18n.changeLanguage(locale);
    const items = buildSettingsSearchItems(i18n.t.bind(i18n), [], [], [], 'linux');
    for (const platform of ['darwin', 'win32']) {
      expect(
        buildSettingsSearchItems(i18n.t.bind(i18n), [], [], [], platform).some(
          (item) => item.id === 'general-lid-awake',
        ),
      ).toBe(false);
    }
    for (const id of ['general-prevent-sleep', 'general-lid-awake']) {
      const item = items.find((item) => item.id === id);
      expect(item?.section).toBe('general');
      expect(item?.label).not.toContain('settings.power');
      expect(item?.keywords).toContain('sleep');
      expect(item?.keywords).toContain('合盖');
    }
  }
});
