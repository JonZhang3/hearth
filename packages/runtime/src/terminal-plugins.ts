import { pluginInvocation } from '@hearth/core';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import {
  mkdirSync,
  writeFileSync,
  cpSync,
  existsSync,
  mkdtempSync,
  renameSync,
  rmSync,
} from 'node:fs';
import { homedir } from 'node:os';
import { basename, join } from 'node:path';
import type { PluginRegistry } from './plugin-registry.ts';
import type { ProviderTerminalLaunch } from './provider-registry.ts';
import { HearthRuntimeError } from './errors.ts';
import { z } from 'zod';

const OpenCodeOverrides = z
  .object({
    command: z.record(z.string(), z.unknown()).optional(),
  })
  .passthrough();

/** Adds only process-scoped resources; account homes and native configuration remain intact. */
export async function prepareTerminalPlugins(
  registry: PluginRegistry,
  launch: ProviderTerminalLaunch,
  cwd: string,
  readHelp = async () => {
    const result = await promisify(execFile)(launch.executable, ['--help'], {
      cwd,
      env: launch.environment,
      timeout: 10_000,
      maxBuffer: 1024 * 1024,
    });
    return result.stdout + result.stderr;
  },
  base?: string,
): Promise<ProviderTerminalLaunch> {
  const enabled = registry.list().filter((entry) => entry.enabled);
  if (!enabled.length) return launch;
  const unavailable = () =>
    new HearthRuntimeError(
      'PLUGIN_CLI_UNAVAILABLE',
      'This CLI cannot load Hearth plugins. Update the CLI or disable the plugin in Settings → Plugins. Chat remains available.',
    );
  if (launch.agent === 'opencode' && launch.args[0] === 'attach') throw unavailable();
  const help = await readHelp().catch(() => {
    throw unavailable();
  });
  const expected = { claude: '--plugin-dir', codex: 'plugin', pi: '--skill', opencode: 'opencode' }[
    launch.agent
  ];
  if (!help.includes(expected)) throw unavailable();
  const root = registry.materialize(base);
  const args = [...launch.args];
  const environment = { ...launch.environment };
  const json = (path: string, value: unknown) => {
    mkdirSync(join(path, '..'), { recursive: true, mode: 0o700 });
    writeFileSync(path, JSON.stringify(value), { mode: 0o600 });
  };
  if (launch.agent === 'claude') {
    for (const plugin of enabled) {
      const directory = join(root, plugin.name);
      json(join(directory, '.claude-plugin', 'plugin.json'), {
        name: `hearth-${plugin.name}`,
        version: plugin.version,
        description: plugin.description,
      });
      args.push('--plugin-dir', directory);
    }
  } else if (launch.agent === 'codex') {
    for (const plugin of registry.list())
      json(join(root, plugin.name, '.codex-plugin', 'plugin.json'), {
        name: plugin.name,
        version: plugin.version,
        description: plugin.description,
        skills: './skills/',
      });
    const marketplace = `hearth-bundled-${basename(root).slice(0, 16)}`;
    const codexHome = environment.CODEX_HOME || join(homedir(), '.codex');
    for (const plugin of enabled) {
      const cache = join(codexHome, 'plugins', 'cache', marketplace, plugin.name, plugin.version);
      if (!existsSync(cache)) {
        mkdirSync(join(cache, '..'), { recursive: true, mode: 0o700 });
        const stage = mkdtempSync(join(codexHome, 'plugins', '.hearth-stage-'));
        try {
          cpSync(join(root, plugin.name), stage, { recursive: true });
          try {
            renameSync(stage, cache);
          } catch (error) {
            if (!existsSync(cache)) throw error;
          }
        } finally {
          rmSync(stage, { recursive: true, force: true });
        }
      }
    }
    json(join(root, '.agents', 'plugins', 'marketplace.json'), {
      name: marketplace,
      owner: { name: 'Hearth' },
      plugins: registry.list().map((plugin) => ({
        name: plugin.name,
        source: { source: 'local', path: `./${plugin.name}` },
        policy: { installation: 'AVAILABLE', authentication: 'ON_INSTALL' },
        description: plugin.description,
      })),
    });
    args.push(
      '--config',
      `marketplaces.${marketplace}.source_type="local"`,
      '--config',
      `marketplaces.${marketplace}.source=${JSON.stringify(root)}`,
    );
    for (const plugin of registry.list())
      args.push('--config', `plugins.${plugin.name}@${marketplace}.enabled=${plugin.enabled}`);
  } else if (launch.agent === 'pi') {
    for (const plugin of enabled)
      for (const component of plugin.components)
        args.push('--skill', join(root, plugin.name, 'skills', component.invocation, 'SKILL.md'));
  } else {
    // Commands expand only when invoked; do not expose bundled skills to automatic discovery.
    let config: z.infer<typeof OpenCodeOverrides>;
    try {
      config = OpenCodeOverrides.parse(
        JSON.parse(
          environment.HEARTH_TERMINAL_MCP_CONFIG ?? environment.OPENCODE_CONFIG_CONTENT ?? '{}',
        ),
      );
    } catch {
      throw unavailable();
    }
    config.command = { ...config.command };
    for (const plugin of enabled)
      for (const component of plugin.components)
        config.command[pluginInvocation(plugin.name, component.invocation)] = {
          description: plugin.description,
          template: registry.read(plugin.id).markdown + '\n\n$ARGUMENTS',
        };
    environment.HEARTH_TERMINAL_MCP_CONFIG = JSON.stringify(config);
  }
  return { ...launch, args, environment };
}
