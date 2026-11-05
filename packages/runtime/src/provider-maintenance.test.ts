import { describe, expect, test } from 'bun:test';
import { mkdir, mkdtemp, rm, symlink, unlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';

import { ProviderMaintenanceManager } from './provider-maintenance.ts';

async function executable(path: string): Promise<string> {
  await mkdir(join(path, '..'), { recursive: true });
  await writeFile(path, '#!/bin/sh\nexit 0\n', { mode: 0o755 });
  return path;
}

describe('Provider maintenance resolution', () => {
  test.skipIf(process.platform !== 'win32')(
    'confirmed installation executes npm.cmd from the selected PATH and reports failures',
    async () => {
      const root = await mkdtemp(join(tmpdir(), 'hearth npm install '));
      const previous = process.env.HEARTH_TEST_NPM_PATH;
      process.env.HEARTH_TEST_NPM_PATH = root;
      try {
        const config = ProviderInstanceConfigSchema.parse({
          instanceId: 'opencode',
          kind: 'opencode',
          displayName: 'OpenCode',
          enabled: true,
          binaryPath: 'opencode',
          environmentVariables: { PATH: 'HEARTH_TEST_NPM_PATH' },
        });
        const manager = new ProviderMaintenanceManager(() => config);
        await writeFile(
          join(root, 'npm.cmd'),
          '@echo off\r\necho %~1 %~2 %~3\r\necho %APPDATA%\r\n',
        );
        const input = {
          instanceId: config.instanceId,
          action: 'install' as const,
          methodId: 'install-npm-global',
        };
        const preview = await manager.prepare(input);
        expect((await manager.execute(preview.resolutionId)).stdout.trim()).toBe(
          `install --global opencode-ai\r\n${process.env.APPDATA}`,
        );
        await writeFile(
          join(root, 'npm.cmd'),
          '@echo off\r\necho installation denied 1>&2\r\nexit /b 7\r\n',
        );
        const failed = await manager.prepare(input);
        await expect(manager.execute(failed.resolutionId)).rejects.toThrow('installation denied');
      } finally {
        if (previous === undefined) delete process.env.HEARTH_TEST_NPM_PATH;
        else process.env.HEARTH_TEST_NPM_PATH = previous;
        await rm(root, { recursive: true, force: true });
      }
    },
  );
  test('resolves only allowlisted method identifiers into fixed commands', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-codex-standalone-'));
    try {
      const binaryPath = await executable(
        join(root, 'packages', 'standalone', 'releases', '1', 'bin', 'codex'),
      );
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
        command: 'malicious-command',
      } as never);
      expect(preview.commandPreview).not.toContain('malicious-command');
      await expect(
        manager.prepare({
          instanceId: config.instanceId,
          action: 'update',
          methodId: 'unknown',
        }),
      ).rejects.toThrow('maintenance method is unavailable');
    } finally {
      await rm(root, { recursive: true, force: true });
    }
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

  test('rejects an oversized installer while streaming the response', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-opencode-size-'));
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (input, init) => {
      expect(init?.signal).toBeInstanceOf(AbortSignal);
      if (String(input).includes('registry.npmjs.org'))
        return Response.json({ version: '1.18.31' });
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
      const binaryPath = await executable(join(root, '.opencode', 'bin', 'opencode'));
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'opencode',
        kind: 'opencode',
        displayName: 'OpenCode',
        enabled: true,
        binaryPath,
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
      await rm(root, { recursive: true, force: true });
    }
  });

  test('revalidates installation ownership after confirmation', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-codex-ownership-'));
    try {
      const installed = await executable(
        join(root, 'packages', 'standalone', 'releases', '1', 'bin', 'codex'),
      );
      const replacement = await executable(join(root, 'custom', 'codex'));
      const binaryPath = join(root, 'bin', 'codex');
      await mkdir(join(root, 'bin'));
      await symlink(installed, binaryPath);
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      await unlink(binaryPath);
      await symlink(replacement, binaryPath);
      await expect(manager.execute(preview.resolutionId)).rejects.toThrow(
        'installation changed before maintenance started',
      );
    } finally {
      await rm(root, { recursive: true, force: true });
    }
  });

  test('reports updates but does not offer execution for an unrecognized Codex install', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-codex-custom-'));
    const originalFetch = globalThis.fetch;
    try {
      const binaryPath = await executable(join(root, 'custom', 'codex'));
      globalThis.fetch = (async (_input) => Response.json({ version: '0.159.0' })) as typeof fetch;
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      await manager.refresh(config, '0.157.0');
      expect(manager.info(config, '0.157.0')).toMatchObject({
        latestVersion: '0.159.0',
        updateAvailable: true,
        methods: [],
      });
      await expect(
        manager.prepare({
          instanceId: config.instanceId,
          action: 'update',
          methodId: 'update-official',
        }),
      ).rejects.toThrow('maintenance method is unavailable');
    } finally {
      globalThis.fetch = originalFetch;
      await rm(root, { recursive: true, force: true });
    }
  });
});
