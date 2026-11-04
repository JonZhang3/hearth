import { expect, test } from 'bun:test';
import { createInstance } from 'i18next';
import { I18NEXT_RESOURCES, SUPPORTED_LOCALES } from '../src/i18n/resources';
import { userErrorMessage } from '../src/renderer/user-error-message';

test('direct Git failures and remote notifications share actionable reasons without leaking diagnostics', async () => {
  const { remoteNotification } =
    await import('../src/renderer/features/source-control/source-control-remote-notifications');
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en' });
  const cases = [
    ['! [rejected] HEAD -> master (fetch first)', 'pushRejected'],
    ['! [rejected] master -> master (non-fast-forward)', 'pushRejected'],
    ['fatal: Authentication failed for https://private.example/repo', 'authFailure'],
    ['remote: Permission denied to private-user. HTTP 403', 'authFailure'],
    ['remote: Permission to private/repo denied to private-user.', 'authFailure'],
    ['git@private.example: Permission denied (publickey).', 'authFailure'],
    ['git@private.example: Permission denied (password).', 'authFailure'],
    ['git@private.example: Permission denied (keyboard-interactive).', 'authFailure'],
    [
      'git@private.example: Permission denied (password,keyboard-interactive).\nfatal: Could not read from remote repository.',
      'authFailure',
    ],
    [
      'git@private.example: Permission denied (keyboard-interactive,publickey,password).',
      'authFailure',
    ],
    ['git@private.example: Permission denied (gssapi-with-mic,hostbased).', 'authFailure'],
    [
      'remote: repository rule violations\n! [remote rejected] (pre-receive hook declined)',
      'policyRejected',
    ],
    ['fatal: unable to access https://private.example: Could not resolve host', 'networkFailure'],
    ['fatal: Not possible to fast-forward, aborting.', 'fastForwardFailed'],
  ] as const;
  for (const locale of SUPPORTED_LOCALES) {
    const t = i18n.getFixedT(locale);
    for (const [message, key] of cases) {
      const wrapped = new Error(`RuntimeRequestError: GIT_OPERATION_FAILED: ${message}`);
      const expected = t(`sourceControl.notifications.${key}`);
      expect(userErrorMessage(wrapped, 'userErrors.git', t)).toBe(expected);
      expect(userErrorMessage({ code: 'GIT_OPERATION_FAILED', message }, 'userErrors.git', t)).toBe(
        expected,
      );
      for (const action of ['fetch', 'sync'] as const) {
        expect(remoteNotification(action, { ok: false, message }, t).description).toBe(expected);
      }
      expect(userErrorMessage(new Error(expected), 'userErrors.git', t)).toBe(expected);
    }
    expect(userErrorMessage('unexpected private diagnostic', 'userErrors.git', t)).toBe(
      t('userErrors.git'),
    );
    expect(userErrorMessage('fetch first', 'userErrors.chat', t)).toBe(t('userErrors.chat'));
  }
});

test('Git filesystem permission failures do not become remote authentication errors', async () => {
  const i18n = createInstance();
  await i18n.init({ resources: I18NEXT_RESOURCES, lng: 'en' });
  for (const locale of SUPPORTED_LOCALES) {
    const t = i18n.getFixedT(locale);
    for (const reason of [
      new Error(
        'GIT_OPERATION_FAILED: fatal: Unable to create [workspace]/.git/index.lock: Permission denied',
      ),
      { code: 'EACCES', message: 'permission denied, unlink private-file' },
      { code: 'EPERM', message: 'operation not permitted, unlink private-file' },
      new Error(
        'RuntimeRequestError: EACCES: authentication failed while reading private credentials',
      ),
      new Error('GIT_OPERATION_FAILED: error: unable to unlink old private-file: Access denied'),
    ]) {
      expect(userErrorMessage(reason, 'userErrors.git', t)).toBe(
        t('workspaceErrors.permissionDenied'),
      );
    }
  }
});
