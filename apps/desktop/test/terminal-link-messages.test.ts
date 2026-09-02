import { describe, expect, test } from 'bun:test';

import { DesktopLocaleSchema } from '@hearth/contracts';

import {
  resolveTerminalLinkLocale,
  terminalLinkMessages,
} from '../src/main/terminal-link-messages';

describe('Terminal native authorization messages', () => {
  test('provides complete localized actions for every supported desktop locale', () => {
    for (const locale of DesktopLocaleSchema.options) {
      const messages = terminalLinkMessages(locale);
      expect(messages.allowTitle.trim()).not.toBe('');
      expect(messages.allowMessage.trim()).not.toBe('');
      expect(messages.allowAndOpen.trim()).not.toBe('');
      expect(messages.openOnce.trim()).not.toBe('');
      expect(messages.cancel.trim()).not.toBe('');
      expect(messages.directoryGrant('/tmp/project')).toContain('/tmp/project');
      expect(messages.openApplicationTitle('Editor')).toContain('Editor');
    }
  });

  test('maps system language tags to the same supported locale families as Renderer', () => {
    expect(resolveTerminalLinkLocale(['fr-FR', 'ja-JP'])).toBe('ja');
    expect(resolveTerminalLinkLocale(['zh-Hans-SG'])).toBe('zh-CN');
    expect(resolveTerminalLinkLocale(['zh-Hant-TW'])).toBe('zh-TW');
    expect(resolveTerminalLinkLocale(['zh-MO'])).toBe('zh-HK');
    expect(resolveTerminalLinkLocale(['invalid', 'de-DE'])).toBe('en');
  });
});
