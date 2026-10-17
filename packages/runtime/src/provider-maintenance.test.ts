import { describe, expect, test } from 'bun:test';
import { mkdir, mkdtemp, realpath, rm, symlink, unlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';

import {
  npmGlobalPrefixFromCommandPath,
  ProviderMaintenanceManager,
} from './provider-maintenance.ts';

async function executable(path: string): Promise<string> {
  await mkdir(join(path, '..'), { recursive: true });
  await writeFile(path, '#!/bin/sh\nexit 0\n', { mode: 0o755 });
  return path;
}

async function fakeBrew(root: string, prefix: string): Promise<string> {
  const brew = join(root, 'bin', 'brew');
  await mkdir(join(root, 'bin'), { recursive: true });
  await writeFile(
    brew,
    `#!/bin/sh
if [ "$1" = "--prefix" ]; then
  printf '%s' ${JSON.stringify(prefix)}
  exit 0
fi
exit 2
`,
    { mode: 0o755 },
  );
  return join(root, 'bin');
}

describe('Provider maintenance resolution', () => {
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
      expect(preview.commandPreview).toBe(`${binaryPath} update`);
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

  test('uses Provider-native update commands for Pi and OpenCode', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-native-provider-'));
    for (const [kind, subcommand] of [
      ['pi', 'update'],
      ['opencode', 'upgrade'],
    ] as const) {
      const binaryPath = kind === 'pi' ? join(root, kind) : await executable(join(root, kind));
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: kind,
        kind,
        displayName: kind,
        enabled: true,
        binaryPath,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      expect(preview.commandPreview).toBe(`${binaryPath} ${subcommand}`);
    }
    await rm(root, { recursive: true, force: true });
  });

  test('uses Homebrew for a Codex cask executable', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-codex-brew-'));
    const pathSource = 'HEARTH_TEST_CODEX_BREW_PATH';
    try {
      const binaryPath = await executable(
        join(root, 'Caskroom', 'codex', '0.155.1', 'bin', 'codex'),
      );
      process.env[pathSource] = await fakeBrew(join(root, 'tools'), await realpath(root));
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath,
        environmentVariables: { PATH: pathSource },
      });
      const manager = new ProviderMaintenanceManager(() => config);
      const preview = await manager.prepare({
        instanceId: config.instanceId,
        action: 'update',
        methodId: 'update-official',
      });
      expect(preview.commandPreview).toBe('brew upgrade --cask codex');
    } finally {
      delete process.env[pathSource];
      await rm(root, { recursive: true, force: true });
    }
  });

  test('uses the pinned official installer for a curl-installed OpenCode binary', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-opencode-installer-'));
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (input) => {
      expect(String(input)).toBe('https://registry.npmjs.org/opencode-ai/latest');
      return Response.json({ version: '1.18.31' });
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
      expect(preview.commandPreview).toBe(
        'curl -fsSL https://opencode.ai/install | bash -s -- --version 1.18.31 --no-modify-path',
      );
    } finally {
      globalThis.fetch = originalFetch;
      await rm(root, { recursive: true, force: true });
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
      const binaryPath = await executable(
        join(homePath, 'lib', 'node_modules', '@anthropic-ai', 'claude-code', 'cli.js'),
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
        binaryPath,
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
    const pathSource = 'HEARTH_TEST_OPENCODE_BREW_PATH';
    const originalFetch = globalThis.fetch;
    try {
      const binaryPath = await executable(
        join(root, 'Cellar', 'opencode', '1.18.30', 'bin', 'opencode'),
      );
      process.env[pathSource] = await fakeBrew(join(root, 'tools'), await realpath(root));
      globalThis.fetch = (async (input) => {
        expect(String(input)).toBe('https://formulae.brew.sh/api/formula/opencode.json');
        return Response.json({ versions: { stable: '1.18.31' } });
      }) as typeof fetch;
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'opencode',
        kind: 'opencode',
        displayName: 'OpenCode',
        enabled: true,
        binaryPath,
        environmentVariables: { PATH: pathSource },
      });
      const manager = new ProviderMaintenanceManager(() => config);
      await manager.refresh(config, '1.18.30');
      expect(manager.info(config, '1.18.30')).toMatchObject({
        latestVersion: '1.18.31',
        updateAvailable: true,
      });
    } finally {
      globalThis.fetch = originalFetch;
      delete process.env[pathSource];
      await rm(root, { recursive: true, force: true });
    }
  });

  test('keeps Provider refresh best-effort when update discovery is offline', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-opencode-offline-'));
    const originalFetch = globalThis.fetch;
    globalThis.fetch = (async (_input): Promise<Response> => {
      throw new Error('offline');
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
      await expect(manager.refresh(config, '1.18.30')).resolves.toBeUndefined();
      expect(manager.info(config, '1.18.30').checking).toBe(false);
    } finally {
      globalThis.fetch = originalFetch;
      await rm(root, { recursive: true, force: true });
    }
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

  test('bypasses cached discovery for an explicit refresh', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-codex-refresh-'));
    const originalFetch = globalThis.fetch;
    let requests = 0;
    try {
      const binaryPath = await executable(
        join(root, 'lib', 'node_modules', '@openai', 'codex', 'bin', 'codex.js'),
      );
      globalThis.fetch = (async (_input) => {
        requests += 1;
        return Response.json({ version: requests === 1 ? '0.158.0' : '0.159.0' });
      }) as typeof fetch;
      const config = ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath,
      });
      const manager = new ProviderMaintenanceManager(() => config);
      await manager.refresh(config, '0.157.0');
      await manager.refresh(config, '0.157.0');
      expect(requests).toBe(1);
      await manager.refresh(config, '0.157.0', { force: true });
      expect(requests).toBe(2);
      expect(manager.info(config, '0.157.0').latestVersion).toBe('0.159.0');
    } finally {
      globalThis.fetch = originalFetch;
      await rm(root, { recursive: true, force: true });
    }
  });

  test('uses the owning global package manager for Codex updates', async () => {
    const root = await mkdtemp(join(tmpdir(), 'hearth-codex-managers-'));
    try {
      const resolvedRoot = await realpath(root);
      const cases = [
        {
          binaryPath: join(root, '.vite-plus', 'bin', 'codex'),
          preview: 'vp i -g @openai/codex',
        },
        {
          binaryPath: join(root, '.bun', 'bin', 'codex'),
          preview: 'bun add --global @openai/codex@latest',
        },
        {
          binaryPath: join(root, '.local', 'share', 'pnpm', 'codex'),
          preview: 'pnpm add --global @openai/codex@latest',
        },
        {
          binaryPath: join(
            root,
            'node',
            'lib',
            'node_modules',
            '@openai',
            'codex',
            'bin',
            'codex.js',
          ),
          preview: `npm install --global --prefix ${join(resolvedRoot, 'node')} --allow-scripts=@openai/codex @openai/codex@latest`,
        },
      ];
      for (const [index, entry] of cases.entries()) {
        await executable(entry.binaryPath);
        const config = ProviderInstanceConfigSchema.parse({
          instanceId: `codex-${index}`,
          kind: 'codex',
          displayName: 'Codex',
          enabled: true,
          binaryPath: entry.binaryPath,
        });
        const manager = new ProviderMaintenanceManager(() => config);
        const preview = await manager.prepare({
          instanceId: config.instanceId,
          action: 'update',
          methodId: 'update-official',
        });
        expect(preview.commandPreview).toBe(entry.preview);
      }
    } finally {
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

  test('recognizes only exact npm global package layouts', () => {
    expect(
      npmGlobalPrefixFromCommandPath(
        '/opt/node/lib/node_modules/@openai/codex/bin/codex.js',
        '@openai/codex',
      ),
    ).toBe('/opt/node');
    expect(
      npmGlobalPrefixFromCommandPath(
        '/work/node_modules/tool/lib/node_modules/@openai/codex/bin/codex.js',
        '@openai/codex',
      ),
    ).toBeNull();
    expect(
      npmGlobalPrefixFromCommandPath(
        '/Users/example/.local/share/mise/installs/bun/1/lib/node_modules/@openai/codex/bin/codex.js',
        '@openai/codex',
      ),
    ).toBeNull();
  });
});
