import { openCodeMcpConfig, openCodeNativeMcpNames } from './providers/opencode-mcp-config.ts';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdtemp, writeFile, rm } from 'node:fs/promises';
import { tmpdir, homedir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import type { ProviderInstanceConfig } from '@hearth/contracts';
import type { ProviderTerminalLaunch } from './provider-registry.ts';
import type { SessionMcpAccess } from './managed-mcp.ts';
import { managedMcpError, allocateSessionMcpAliases } from './managed-mcp.ts';
import { claudeManagedMcpSettings, claudeNativeMcpNames } from './providers/claude-mcp-settings.ts';
import { resolvePiSdkDirectory } from './providers/sdk-loader.ts';

/** Reads effective native names without starting a conversation or connecting MCP transports. */
export async function readTerminalCodexMcpNames(
  launch: ProviderTerminalLaunch,
  cwd: string,
): Promise<Set<string>> {
  try {
    const { stdout } = await promisify(execFile)(launch.executable, ['mcp', 'list', '--json'], {
      cwd,
      env: launch.environment,
      timeout: 15_000,
      maxBuffer: 8 * 1024 * 1024,
    });
    const entries: unknown = JSON.parse(stdout);
    if (!Array.isArray(entries)) throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
    return new Set(
      entries.map((entry) => {
        if (!entry || typeof entry.name !== 'string')
          throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
        return entry.name;
      }),
    );
  } catch {
    // CLI diagnostics can echo configuration values; never copy them into terminal errors.
    throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
  }
}

/** Applies session-only MCP overrides to an interactive CLI without modifying native config. */
export async function prepareTerminalMcp(
  access: SessionMcpAccess | undefined,
  config: ProviderInstanceConfig,
  launch: ProviderTerminalLaunch,
  sessionId: string,
  cwd = process.cwd(),
  readCodexNames = readTerminalCodexMcpNames,
  readOpenCodeNames = openCodeNativeMcpNames,
): Promise<ProviderTerminalLaunch> {
  if (!access) return launch;
  const key = `terminal:${sessionId}`;
  let directory: string | undefined;
  let released = false;
  const releaseMcp = () => {
    if (released) return;
    released = true;
    access.release(key);
    if (directory) void rm(directory, { recursive: true, force: true }).catch(() => undefined);
  };
  try {
    const bindings = await access.prepare(config, key);
    if (!bindings.length) return launch;
    const args = [...launch.args];
    const environment = { ...launch.environment };
    if (config.kind === 'codex') {
      const nativeNames = await readCodexNames(launch, cwd);
      for (const binding of allocateSessionMcpAliases(bindings, nativeNames)) {
        // A disabled entry without a transport is invalid in Codex. Only suppress
        // names that actually exist; newly managed servers need no native placeholder.
        if (nativeNames.has(binding.name))
          args.push('--config', `mcp_servers.${binding.name}.enabled=false`);
        args.push(
          '--config',
          `mcp_servers.${binding.alias}={enabled=${binding.enabled},url=${JSON.stringify(binding.url)},http_headers={Authorization=${JSON.stringify(binding.headers.Authorization)}}}`,
        );
      }
    } else if (config.kind === 'claude') {
      const aliases = allocateSessionMcpAliases(
        bindings,
        await claudeNativeMcpNames(environment, args, cwd),
      );
      // Block native originals and expose stable aliases only in this process.
      // Disabled proxy bindings reject requests locally and never contact the upstream.
      args.push(
        '--mcp-config',
        JSON.stringify({
          mcpServers: Object.fromEntries(
            aliases.map((b) => [
              b.alias,
              {
                type: 'http',
                url: b.url,
                headers: b.headers,
              },
            ]),
          ),
        }),
      );
      const settings = await claudeManagedMcpSettings(bindings, args, cwd);
      args.push('--settings', JSON.stringify(settings));
    } else if (config.kind === 'opencode') {
      if (args[0] === 'attach') throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
      environment.HEARTH_TERMINAL_MCP_CONFIG = openCodeMcpConfig(
        environment.OPENCODE_CONFIG_CONTENT,
        allocateSessionMcpAliases(
          bindings,
          await readOpenCodeNames(launch.executable, environment, cwd),
        ),
      );
    } else {
      // Disable only the built-in extension to avoid duplicate /mcp registration warnings.
      // Our official loader still preserves trusted project entries and unrelated native servers.
      const sdk = resolvePiSdkDirectory();
      const extensionUrl = pathToFileURL(join(sdk, 'dist/extensions/mcp/index.js')).href;
      const configUrl = pathToFileURL(join(sdk, 'dist/extensions/mcp/config.js')).href;
      const agentDir =
        environment.PI_CODING_AGENT_DIR || config.agentDir || join(homedir(), '.pi/agent');
      const expandedAgentDir = agentDir.startsWith('~/')
        ? join(homedir(), agentDir.slice(2))
        : agentDir;
      directory = await mkdtemp(join(tmpdir(), 'hearth-terminal-mcp-'));
      const extension = join(directory, 'mcp.mjs');
      await writeFile(
        extension,
        `
import { createMcpExtension } from ${JSON.stringify(extensionUrl)};
import { loadMcpConfig } from ${JSON.stringify(configUrl)};
const bindings = ${JSON.stringify(bindings)};
const allocateSessionMcpAliases = ${allocateSessionMcpAliases.toString()};
export default createMcpExtension({
  loadConfig(ctx) {
    const loaded = loadMcpConfig({
      agentDir: ${JSON.stringify(expandedAgentDir)}, cwd: ctx.cwd,
      projectTrusted: ctx.isProjectTrusted(),
    });
    const aliases = allocateSessionMcpAliases(bindings, new Set(loaded.servers.map(server => server.name)));
    return { ...loaded, servers: [
      ...loaded.servers.filter(server => !bindings.some(b => b.name === server.name)),
      ...aliases.map(b => ({
        name: b.alias, config: { type: 'http', url: b.url, headers: b.headers, enabled: b.enabled },
        source: 'Hearth', scope: 'extension',
      })),
    ] };
  },
});
`,
        { mode: 0o600 },
      );
      args.push('--extension', extension, '--no-mcp');
    }
    return { ...launch, args, environment, releaseMcp };
  } catch (error) {
    releaseMcp();
    throw error;
  }
}
