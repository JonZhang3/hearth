import { describe, expect, test } from 'bun:test';

import { SETTINGS_NAVIGATION_GROUPS } from '../src/renderer/features/settings/settings-navigation';

describe('Settings navigation', () => {
  test('groups only implemented destinations in the intended order', () => {
    expect(SETTINGS_NAVIGATION_GROUPS).toEqual([
      {
        labelKey: 'settings.groups.general',
        sections: ['general', 'notifications', 'appearance', 'shortcuts'],
      },
      {
        labelKey: 'settings.groups.workflow',
        sections: ['git-source-control', 'ssh'],
      },
      {
        labelKey: 'settings.groups.aiCapabilities',
        sections: ['providers', 'plugins', 'skills', 'mcp'],
      },
      { labelKey: 'settings.archive.group', sections: ['archived-chats'] },
    ]);
  });
});
