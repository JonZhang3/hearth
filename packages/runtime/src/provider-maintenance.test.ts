import { describe, expect, test } from 'bun:test';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';

import { ProviderMaintenanceManager } from './provider-maintenance.ts';

describe('Provider maintenance resolution', () => {
  test('resolves only allowlisted method identifiers into fixed commands', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: '/tmp/user-controlled',
    });
    const manager = new ProviderMaintenanceManager(() => config);
    const preview = await manager.prepare({
      instanceId: config.instanceId,
      action: 'update',
      methodId: 'update-official',
      command: 'malicious-command',
    } as never);
    expect(preview.commandPreview).toBe('/tmp/user-controlled update');
    await expect(
      manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'unknown',
      }),
    ).rejects.toThrow('maintenance method is unavailable');
  });

  test('rejects maintenance while the Provider is disabled', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: false,
      binaryPath: 'codex',
    });
    const manager = new ProviderMaintenanceManager(() => config);

    await expect(
      manager.prepare({
        instanceId: config.instanceId,
        action: 'install',
        methodId: 'install-npm-global',
      }),
    ).rejects.toThrow('Enable the Provider before running maintenance');
  });

  test('uses Provider-native update commands for Pi and OpenCode', async () => {
    for (const [kind, subcommand] of [
      ['pi', 'update'],
      ['opencode', 'upgrade'],
    ] as const) {
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: kind,
        kind,
        displayName: kind,
        enabled: true,
        binaryPath: `/tools/${kind}`,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      expect(preview.commandPreview).toBe(`/tools/${kind} ${subcommand}`);
    }
  });

  test('uses Homebrew for a Codex cask executable', async () => {
    const config = ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: '/opt/homebrew/Caskroom/codex/0.155.1/bin/codex',
    });
    const manager = new ProviderMaintenanceManager(() => config);
    const preview = await manager.prepare({
      instanceId: config.instanceId,
      action: 'update',
      methodId: 'update-official',
    });
    expect(preview.commandPreview).toBe('brew upgrade --cask codex');
  });

  test('uses the pinned official installer for a curl-installed OpenCode binary', async () => {
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (input) => {
      expect(String(input)).toBe('https://registry.npmjs.org/opencode-ai/latest');
      return Response.json({ version: '1.18.31' });
    }) as typeof fetch;
    try {
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'opencode',
        kind: 'opencode',
        displayName: 'OpenCode',
        enabled: true,
        binaryPath: '/Users/example/.opencode/bin/opencode',
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      expect(preview.commandPreview).toBe(
        'curl -fsSL https://opencode.ai/install | bash -s -- --version 1.18.31 --no-modify-path',
      );
    } finally {
      globalThis.fetch = originalFetch;
    }
  });

  test('preserves the configured stable channel for a Node-installed Claude binary', async () => {
    const homePath = await mkdtemp(join(tmpdir(), 'hearth-claude-channel-'));
    const originalFetch = globalThis.fetch;
    try {
      await mkdir(join(homePath, '.claude'));
      await writeFile(
        join(homePath, '.claude', 'settings.json'),
        JSON.stringify({ autoUpdatesChannel: 'stable' }),
      );
      globalThis.fetch = (async (input) => {
        expect(String(input)).toBe(
          'https://registry.npmjs.org/%40anthropic-ai%2Fclaude-code/stable',
        );
        return Response.json({ version: '2.1.0' });
      }) as typeof fetch;
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'claude',
        kind: 'claude',
        displayName: 'Claude Code',
        enabled: true,
        binaryPath: '/opt/node_modules/@anthropic-ai/claude-code/cli.js',
        homePath,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      await manager.refresh(config, '2.0.0');
      expect(manager.info(config, '2.0.0')).toMatchObject({
        latestVersion: '2.1.0',
        updateAvailable: true,
      });
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      expect(preview.commandPreview).toBe('npm install --global @anthropic-ai/claude-code@stable');
    } finally {
      globalThis.fetch = originalFetch;
      await rm(homePath, { recursive: true, force: true });
    }
  });

  test('queries the Homebrew formula metadata for OpenCode', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-opencode-brew-'));
    const binPath = join(root, 'bin');
    const pathSource = 'HEARTH_TEST_OPENCODE_BREW_PATH';
    try {
      await mkdir(binPath);
      await writeFile(
        join(binPath, 'brew'),
        `#!/bin/sh
if [ "$*" = "info --json=v2 opencode" ]; then
  printf '%s' '{"formulae":[{"versions":{"stable":"1.18.31"}}]}'
  exit 0
fi
exit 2
`,
        { mode: 0o755 },
      );
      process.env[pathSource] = `${binPath}:${process.env.PATH ?? ''}`;
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'opencode',
        kind: 'opencode',
        displayName: 'OpenCode',
        enabled: true,
        binaryPath: '/opt/homebrew/Cellar/opencode/1.18.30/bin/opencode',
        environmentVariables: { PATH: pathSource },
      });
      const manager = new ProviderMaintenanceManager(() => config);
      await manager.refresh(config, '1.18.30');
      expect(manager.info(config, '1.18.30')).toMatchObject({
        latestVersion: '1.18.31',
        updateAvailable: true,
      });
    } finally {
      delete process.env[pathSource];
      await rm(root, { recursive: true, force: true });
    }
  });

  test('keeps Provider refresh best-effort when update discovery is offline', async () => {
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (_input): Promise<Response> => {
      throw new Error('offline');
    }) as typeof fetch;
    try {
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'opencode',
        kind: 'opencode',
        displayName: 'OpenCode',
        enabled: true,
        binaryPath: '/Users/example/.opencode/bin/opencode',
      });
      const manager = new ProviderMaintenanceManager(() => config);
      await expect(manager.refresh(config, '1.18.30')).resolves.toBeUndefined();
      expect(manager.info(config, '1.18.30').checking).toBe(false);
    } finally {
      globalThis.fetch = originalFetch;
    }
  });

  test('rejects an oversized installer while streaming the response', async () => {
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (_input, init) => {
      expect(init?.signal).toBeInstanceOf(AbortSignal);
      const chunk = new Uint8Array(1024 * 1024 + 1);
      return new Response(
        new ReadableStream({
          start(controller) {
            controller.enqueue(chunk);
            controller.enqueue(chunk);
            controller.close();
          },
        }),
      );
    }) as typeof fetch;
    try {
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: '/Users/example/.local/bin/codex',
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      await expect(manager.execute(preview.resolutionId)).rejects.toThrow(
        'Installer script exceeded the allowed size',
      );
    } finally {
      globalThis.fetch = originalFetch;
    }
  });
});
