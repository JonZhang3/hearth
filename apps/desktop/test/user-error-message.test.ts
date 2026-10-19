import { expect, test } from 'bun:test';
import { createInstance } from 'i18next';
import { I18NEXT_RESOURCES, SUPPORTED_LOCALES, TRANSLATION_CATALOGS } from '../src/i18n/resources';
import { userErrorMessage } from '../src/renderer/user-error-message';

test('error presentation preserves actionable distinctions in every supported language', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en' });
  for (const locale of SUPPORTED_LOCALES) {
    const t = i18n.getFixedT(locale);
    const present = (reason: unknown) => userErrorMessage(reason, 'userErrors.chat', t);
    expect(present({ code: 'CHAT_IMAGE_SIZE', message: 'private diagnostic' })).toBe(
      t('chatComposer.imageLimit'),
    );
    expect(present(new Error('RuntimeRequestError: CHAT_FILE_SIZE: /private/file'))).toBe(
      t('userErrors.fileSize'),
    );
    expect(present('SSH_HOST_KEY_REJECTED: fingerprint')).toBe(t('userErrors.hostKey'));
    expect(present('SSH_AUTHENTICATION_CANCELED')).toBe(t('userErrors.cancelled'));
    expect(present('SSH_AUTHENTICATION_TIMEOUT')).toBe(t('userErrors.auth'));
    expect(present('REMOTE_OUTCOME_UNKNOWN: EPIPE')).toBe(t('userErrors.outcomeUnknown'));
    expect(present('Waiting for confirmation of the submitted message.')).toBe(
      t('userErrors.outcomeUnknown'),
    );
    expect(present('CHAT_WRITER_CONFLICT')).toBe(t('userErrors.busy'));
    expect(present('CHAT_PLAN_UNAVAILABLE')).toBe(t('userErrors.planUnavailable'));
    expect(present(new Error('This plan is no longer available.'))).toBe(
      t('userErrors.planUnavailable'),
    );
    expect(
      present({ code: 'CHAT_ARCHIVE_BUSY', message: 'Finish the active task before archiving.' }),
    ).toBe(t('userErrors.archiveBusy'));
    expect(
      present(
        new Error(
          "Error invoking remote method 'hearth:chat:manage': RuntimeRequestError: CHAT_ARCHIVE_BUSY: Finish the active task before archiving.",
        ),
      ),
    ).toBe(t('userErrors.archiveBusy'));
    expect(present('GIT_CHANGE_STALE')).toBe(t('userErrors.stale'));
    expect(present('Author identity unknown')).toBe(t('userErrors.gitIdentity'));
    expect(present('CONFLICT (content): Merge conflict in private-file')).toBe(
      t('userErrors.gitConflict'),
    );
    expect(present('HTTP 429: token=secret')).toBe(t('userErrors.rateLimit'));
    expect(present('REMOTE_RELAY_UPGRADE_REQUIRED')).toBe(
      t('ssh.relayMessages.REMOTE_RELAY_UPGRADE_REQUIRED'),
    );
    for (const key of [
      'editor.saveConflict',
      'chatComposer.imageLimit',
      'chatComposer.draftBusy',
      'chatFileLink.notFound',
      'browser.annotationNoActiveAgent',
    ] as const) {
      expect(present(new Error(t(key)))).toBe(t(key));
    }
    for (const unknown of [
      null,
      undefined,
      42,
      {},
      { message: 42 },
      new Error('secret stack trace'),
      'unexpected failure',
    ]) {
      expect(present(unknown)).toBe(t('userErrors.chat'));
    }
  }
});

test('new error catalogs have complete non-empty translations', () => {
  for (const catalog of Object.values(TRANSLATION_CATALOGS)) {
    for (const section of ['userErrors', 'workspaceErrors'] as const) {
      expect(Object.keys(catalog[section]).sort()).toEqual(
        Object.keys(TRANSLATION_CATALOGS.en[section]).sort(),
      );
      expect(
        Object.values(catalog[section]).every((message) => message.trim().length > 0),
      ).toBeTrue();
    }
  }
});

test('terminal notices distinguish known causes and preserve operation-specific fallbacks', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en' });
  for (const locale of SUPPORTED_LOCALES) {
    const t = i18n.getFixedT(locale);
    for (const [code, key] of [
      ['TERMINAL_CWD_UNAVAILABLE', 'terminalDirectoryUnavailable'],
      ['TERMINAL_SPAWN_FAILED', 'terminalStartFailed'],
      ['TERMINAL_SESSION_NOT_FOUND', 'terminalSessionMissing'],
      ['TERMINAL_NOT_WRITABLE', 'terminalNotWritable'],
      ['TERMINAL_TARGET_UNAVAILABLE', 'terminalTargetUnavailable'],
      ['TERMINAL_SNAPSHOT_TOO_LARGE', 'terminalSnapshotTooLarge'],
    ] as const) {
      expect(
        userErrorMessage(
          new Error(`RuntimeRequestError: ${code}: /private/workspace`),
          'workspaceErrors.terminalConnectFailed',
          t,
        ),
      ).toBe(t(`workspaceErrors.${key}`));
    }
    for (const key of [
      'terminalInputFailed',
      'terminalClipboardFailed',
      'terminalDisplayFailed',
      'terminalResizeFailed',
      'terminalConnectFailed',
      'terminalClearFailed',
    ] as const) {
      expect(userErrorMessage(new Error('private diagnostic'), `workspaceErrors.${key}`, t)).toBe(
        t(`workspaceErrors.${key}`),
      );
    }
    // Specific actionable system errors still take priority over a wrapped terminal failure.
    expect(
      userErrorMessage('TERMINAL_SPAWN_FAILED: EACCES', 'workspaceErrors.terminalConnectFailed', t),
    ).toBe(t('workspaceErrors.permissionDenied'));
  }
});

test('simulator errors hide native diagnostics in every supported locale', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en' });
  for (const locale of SUPPORTED_LOCALES) {
    const t = i18n.getFixedT(locale);
    const raw = new Error(
      "Error invoking remote method 'hearth:simulator:shutdown': RuntimeRequestError: device_operation_failed: CoreSimulator code=405 /private/device",
    );
    expect(userErrorMessage(raw, 'userErrors.simulator', t)).toBe(t('userErrors.simulator'));
    expect(
      userErrorMessage(new Error('stale_attachment: private details'), 'userErrors.simulator', t),
    ).toBe(t('userErrors.simulatorDisconnected'));
    expect(userErrorMessage('unknown decoder error', 'userErrors.simulatorPreview', t)).toBe(
      t('userErrors.simulatorPreview'),
    );
  }
});
