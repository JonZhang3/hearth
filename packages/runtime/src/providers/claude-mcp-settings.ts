import { readFile } from 'node:fs/promises';
import { resolve, join, dirname } from 'node:path';
import { homedir } from 'node:os';
import { asRecord } from './shared.ts';
import { managedMcpError } from '../managed-mcp.ts';
import type { SessionMcpBinding } from '../managed-mcp.ts';

/** Merge CLI settings and suppress native originals only for this Claude process. */
export async function claudeManagedMcpSettings(
  bindings: SessionMcpBinding[],
  args: string[],
  cwd: string,
): Promise<Record<string, unknown>> {
  let settings: Record<string, unknown> = {};
  for (let index = 0; index < args.length; index++) {
    const argument = args[index]!;
    if (argument !== '--settings' && !argument.startsWith('--settings=')) continue;
    const separate = argument === '--settings';
    const value = separate ? args[index + 1] : argument.slice('--settings='.length);
    if (!value) throw new Error('Missing Claude settings value');
    const parsed = JSON.parse(
      value.trimStart().startsWith('{') ? value : await readFile(resolve(cwd, value), 'utf8'),
    );
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
      throw new Error('Invalid Claude settings object');
    settings = parsed;
    args.splice(index, separate ? 2 : 1);
    index--;
  }
  return {
    ...settings,
    deniedMcpServers: [
      ...(Array.isArray(settings.deniedMcpServers) ? settings.deniedMcpServers : []),
      ...bindings.map(({ name }) => ({ serverName: name })),
    ],
  };
}

/** Reserve native names without health-checking servers or starting an agent. Plugin
 * servers use the plugin namespace and cannot collide with Hearth's plain aliases. */
export async function claudeNativeMcpNames(
  environment: NodeJS.ProcessEnv,
  args: string[],
  cwd: string,
): Promise<Set<string>> {
  const names = new Set<string>();
  const collect = (value: unknown) => {
    const config = asRecord(value);
    for (const name of Object.keys(asRecord(config?.mcpServers) ?? {})) names.add(name);
    // Reserve all project-local entries, including when cwd resolves through a symlink.
    for (const project of Object.values(asRecord(config?.projects) ?? {}))
      for (const name of Object.keys(asRecord(asRecord(project)?.mcpServers) ?? {}))
        names.add(name);
  };
  const read = async (path: string, optional = true, tolerateMalformed = false) => {
    try {
      collect(JSON.parse(await readFile(path, 'utf8')));
    } catch (error) {
      if (optional && (error as NodeJS.ErrnoException).code === 'ENOENT') return;
      // Claude warns and skips malformed auto-discovered project files. They do
      // not contribute native names and must not block otherwise valid overrides.
      if (tolerateMalformed && error instanceof SyntaxError) return;
      throw managedMcpError('MCP_CONFIG_INVALID');
    }
  };
  const home = environment.HOME || environment.USERPROFILE || homedir();
  const configDir = resolve(cwd, environment.CLAUDE_CONFIG_DIR || home);
  await read(join(configDir, '.claude.json'));
  const managedRoot =
    process.platform === 'darwin'
      ? '/Library/Application Support/ClaudeCode'
      : process.platform === 'win32'
        ? join(environment.ProgramFiles || 'C:\\Program Files', 'ClaudeCode')
        : '/etc/claude-code';
  await read(join(managedRoot, 'managed-mcp.json'));
  for (let directory = resolve(cwd); ; directory = dirname(directory)) {
    await read(join(directory, '.mcp.json'), true, true);
    if (dirname(directory) === directory) break;
  }
  for (let index = 0; index < args.length; index++) {
    const arg = args[index]!;
    if (arg !== '--mcp-config' && !arg.startsWith('--mcp-config=')) continue;
    const values: string[] = [];
    if (arg.startsWith('--mcp-config=')) values.push(arg.slice('--mcp-config='.length));
    else while (args[index + 1] && !args[index + 1]!.startsWith('-')) values.push(args[++index]!);
    for (const value of values) {
      if (value.trimStart().startsWith('{')) {
        try {
          collect(JSON.parse(value));
        } catch {
          throw managedMcpError('MCP_CONFIG_INVALID');
        }
      } else await read(resolve(cwd, value), false);
    }
  }
  return names;
}
