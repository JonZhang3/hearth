import { expect, test } from 'bun:test';
import { createInstance } from 'i18next';
import { I18NEXT_RESOURCES, SUPPORTED_LOCALES } from '../src/i18n/resources';
import { workspaceErrorMessage } from '../src/renderer/features/workspace/workspace-error-message';

test('workspace failures use localized recovery guidance without exposing IPC diagnostics', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'zh-CN', fallbackLng: 'en' });
  const wrapped =
    "Error invoking remote method 'hearth:terminal:create-provider-tab': RuntimeRequestError: PROVIDER_NOT_READY: Provider instance claude cannot start an interactive CLI.";
  for (const locale of SUPPORTED_LOCALES) {
    const t = i18n.getFixedT(locale);
    expect(workspaceErrorMessage(wrapped, t)).toBe(t('workspaceErrors.providerUnavailable'));
    expect(workspaceErrorMessage('EACCES: /private/user/file', t)).toBe(
      t('workspaceErrors.permissionDenied'),
    );
    expect(workspaceErrorMessage('ENOENT: /private/user/file', t)).toBe(
      t('workspaceErrors.fileMissing'),
    );
    expect(workspaceErrorMessage('TERMINAL_SPAWN_FAILED: ENOENT', t)).toBe(
      t('workspaceErrors.terminalUnavailable'),
    );
    expect(workspaceErrorMessage(t('editor.saveConflict'), t)).toBe(t('editor.saveConflict'));
    for (const unknown of [
      'secret payload and stack trace',
      '',
      'Error: Unexpected database failure',
    ]) {
      expect(workspaceErrorMessage(unknown, t)).toBe(t('workspaceErrors.generic'));
    }
  }
});
