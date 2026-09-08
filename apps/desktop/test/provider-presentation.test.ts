import { describe, expect, test } from 'bun:test';
import { ProviderSettingsEntrySchema, type ProviderSettingsEntry } from '@hearth/contracts';

import { getProviderStatusPresentation, getProviderVersionLabel, getProviderVersionPresentation, redactSensitiveText } from '../src/renderer/features/settings/provider-presentation';

function entry(overrides: { enabled?: boolean; status?: NonNullable<ProviderSettingsEntry['snapshot']>['status']; installed?: boolean; auth?: NonNullable<ProviderSettingsEntry['snapshot']>['auth']; message?: string; version?: string; latestVersion?: string; updateAvailable?: boolean } = {}): ProviderSettingsEntry {
  return ProviderSettingsEntrySchema.parse({
    config: {
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: overrides.enabled ?? true,
      binaryPath: 'codex',
      environmentBindings: [],
    },
    snapshot: {
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      status: overrides.status ?? 'ready',
      installed: overrides.installed ?? true,
      auth: overrides.auth ?? { status: 'unknown' },
      version: overrides.version ?? 'codex-cli 0.151.0',
      ...(overrides.message ? { message: overrides.message } : {}),
      models: [],
      capabilities: { provider: 'codex', resume: true, features: [] },
      checkedAt: '2026-08-31T00:00:00.000Z',
    },
    terminalLaunchable: ['ready', 'unauthenticated'].includes(overrides.status ?? 'ready'),
    isDefault: true,
    maintenance: {
      methods: [],
      latestVersion: overrides.latestVersion ?? null,
      updateAvailable: overrides.updateAvailable ?? false,
      checking: false,
    },
  });
}

describe('Provider settings presentation', () => {
  test('separates authenticated, unknown, and unauthenticated states', () => {
    expect(getProviderStatusPresentation(entry({ auth: { status: 'authenticated' } })).labelKey).toBe('settings.providerStatus.authenticated');
    expect(getProviderStatusPresentation(entry()).detail).toBe('unknown-auth');
    expect(getProviderStatusPresentation(entry({ auth: { status: 'not_required' } }))).toMatchObject({
      labelKey: 'settings.providerStatus.available',
      detail: null,
      tone: 'success',
    });
    expect(getProviderStatusPresentation(entry({ status: 'unauthenticated', auth: { status: 'unauthenticated', loginCommand: 'codex login' } }))).toMatchObject({
      labelKey: 'settings.providerStatus.notAuthenticated',
      detail: 'login',
      tone: 'danger',
    });
  });

  test('normalizes CLI versions and displays available updates', () => {
    expect(getProviderVersionLabel('codex-cli 0.151.0')).toBe('v0.151.0');
    expect(getProviderVersionPresentation(entry({ latestVersion: '0.152.0', updateAvailable: true }))).toEqual({
      kind: 'update',
      current: 'v0.151.0',
      latest: 'v0.152.0',
    });
  });

  test('redacts account text deterministically without exposing its characters', () => {
    const redacted = redactSensitiveText('developer@example.com');
    expect(redacted).toBe(redactSensitiveText('developer@example.com'));
    expect(redacted).not.toContain('developer');
    expect(redacted).toContain('@');
    expect(redacted).toContain('.');
  });
});
