import { describe, expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';

import { ProviderMaintenanceManager } from './provider-maintenance.ts';

describe('Provider maintenance resolution', () => {
  test('resolves only allowlisted method identifiers into fixed commands', () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: '/tmp/user-controlled',
    });
    const manager = new ProviderMaintenanceManager(() => config);
    const preview = manager.prepare({
      instanceId: config.instanceId,
      action: 'update',
      methodId: 'npm-global',
      command: 'malicious-command',
    } as never);
    expect(preview.commandPreview).toBe('npm install --global @openai/codex');
    expect(() =>
      manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'unknown',
      }),
    ).toThrow('maintenance method is unavailable');
  });

  test('rejects maintenance while the Provider is disabled', () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: false,
      binaryPath: 'codex',
    });
    const manager = new ProviderMaintenanceManager(() => config);

    expect(() =>
      manager.prepare({
        instanceId: config.instanceId,
        action: 'install',
        methodId: 'npm-global',
      }),
    ).toThrow('Enable the Provider before running maintenance');
  });
});
