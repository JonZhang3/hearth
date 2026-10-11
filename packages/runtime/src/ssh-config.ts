import { execFile } from 'node:child_process';
import { accessSync, constants, globSync, readFileSync } from 'node:fs';
import { homedir, userInfo } from 'node:os';
import { delimiter, dirname, isAbsolute, join, resolve } from 'node:path';
import { promisify } from 'node:util';
import {
  SshConfigHostListResultSchema,
  SshResolvedConfigSchema,
  type SshConfigHostListResult,
  type SshConfigHostSummary,
  type SshResolvedConfig,
  type SshTarget,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';

const execFileAsync = promisify(execFile);
const MAX_CONFIG_BYTES = 1024 * 1024;
const MAX_CONFIG_FILES = 128;
const MAX_INCLUDE_DEPTH = 16;
const SSH_G_TIMEOUT_MS = 5_000;

interface ParsedHost {
  alias: string;
  hostname?: string;
  port?: number;
  username?: string;
  identityFile?: string;
  proxyCommand?: string;
  proxyJump?: string;
}

function defaultUsername(): string {
  try {
    return userInfo().username;
  } catch {
    return process.env.USER || process.env.USERNAME || 'unknown';
  }
}

function expandHomePath(value: string): string {
  return value.replace(/^~(?=$|[\\/])/, homedir()).replaceAll('%d', homedir());
}

function splitArguments(value: string): string[] {
  const result: string[] = [];
  let current = '';
  let quote: '"' | "'" | undefined;
  for (let index = 0; index < value.length; index += 1) {
    const character = value[index]!;
    if (character === '\\' && index + 1 < value.length) {
      current += value[++index];
    } else if (quote ? character === quote : character === '"' || character === "'") {
      quote = quote ? undefined : (character as '"' | "'");
    } else if (!quote && /\s/.test(character)) {
      if (current) result.push(current);
      current = '';
    } else current += character;
  }
  if (current) result.push(current);
  return result;
}

/** Reads the user config and bounded Include graph for host discovery only. */
function readExpandedConfig(rootPath = join(homedir(), '.ssh', 'config')): string {
  const visited = new Set<string>();
  let totalBytes = 0;

  const visit = (path: string, depth: number): string => {
    const absolute = resolve(path);
    if (depth > MAX_INCLUDE_DEPTH || visited.size >= MAX_CONFIG_FILES || visited.has(absolute))
      return '';
    visited.add(absolute);
    let contents: string;
    try {
      const buffer = readFileSync(absolute);
      totalBytes += buffer.byteLength;
      if (totalBytes > MAX_CONFIG_BYTES)
        throw new HearthRuntimeError(
          'SSH_CONFIG_TOO_LARGE',
          'SSH config exceeds the safe read limit.',
        );
      contents = buffer.toString('utf8');
    } catch (error) {
      if (error instanceof HearthRuntimeError) throw error;
      return '';
    }
    const output: string[] = [];
    for (const line of contents.split(/\r?\n/)) {
      const match = /^\s*Include\s+(.+?)\s*$/i.exec(line);
      if (!match) {
        output.push(line);
        continue;
      }
      const patterns = splitArguments(match[1]!);
      for (const pattern of patterns) {
        const expanded = expandHomePath(pattern);
        const absolutePattern = isAbsolute(expanded) ? expanded : join(dirname(absolute), expanded);
        const paths = /[*?[\]]/.test(absolutePattern)
          ? globSync(absolutePattern).sort()
          : [absolutePattern];
        for (const included of paths) output.push(visit(included, depth + 1));
      }
    }
    return output.join('\n');
  };

  return visit(rootPath, 0);
}

function parseNamedHosts(contents: string): ParsedHost[] {
  const hosts: ParsedHost[] = [];
  let current: ParsedHost[] = [];
  for (const rawLine of contents.split(/\r?\n/)) {
    const line = rawLine.replace(/\s+#.*$/, '').trim();
    if (!line || line.startsWith('#')) continue;
    const [keyword = '', ...parts] = line.split(/\s+/);
    const value = line.slice(keyword.length).trim();
    if (keyword.toLowerCase() === 'host') {
      current = parts
        .filter((alias) => alias && !alias.startsWith('!') && !/[*?[\]]/.test(alias))
        .map((alias) => ({ alias }));
      hosts.push(...current);
      continue;
    }
    for (const host of current) {
      switch (keyword.toLowerCase()) {
        case 'hostname':
          host.hostname ??= value;
          break;
        case 'port': {
          const port = Number(value);
          if (Number.isInteger(port) && port > 0 && port <= 65535) host.port ??= port;
          break;
        }
        case 'user':
          host.username ??= value;
          break;
        case 'identityfile':
          host.identityFile ??= expandHomePath(value);
          break;
        case 'proxycommand':
          host.proxyCommand ??= value;
          break;
        case 'proxyjump':
          host.proxyJump ??= value;
          break;
      }
    }
  }
  return hosts;
}

/** Returns the complete host discovery set after file and byte bounds have been enforced. */
export function discoverSshConfigHosts(
  existingTargets: readonly SshTarget[],
  configPath?: string,
): SshConfigHostSummary[] {
  const imported = new Set(
    existingTargets
      .filter((target) => target.source === 'ssh-config')
      .map((target) => target.configHost?.toLowerCase()),
  );
  const unique = new Map<string, ParsedHost>();
  for (const host of parseNamedHosts(readExpandedConfig(configPath)))
    unique.set(host.alias.toLowerCase(), host);
  return [...unique.values()].map((host) => ({
    alias: host.alias,
    hostname: host.hostname ?? host.alias,
    port: host.port ?? 22,
    username: host.username ?? defaultUsername(),
    ...(host.identityFile ? { identityFile: host.identityFile } : {}),
    ...(host.proxyCommand ? { proxyCommand: host.proxyCommand } : {}),
    ...(host.proxyJump ? { proxyJump: host.proxyJump } : {}),
    alreadyImported: imported.has(host.alias.toLowerCase()),
  }));
}

export function listSshConfigHosts(
  existingTargets: readonly SshTarget[],
  query = '',
  configPath?: string,
): SshConfigHostListResult {
  const normalizedQuery = query.trim().toLowerCase();
  const discovered = discoverSshConfigHosts(existingTargets, configPath);
  const matches = discovered.filter(
    (host) =>
      !normalizedQuery ||
      [host.alias, host.hostname, host.username].some((value) =>
        value?.toLowerCase().includes(normalizedQuery),
      ),
  );
  const hosts = matches.slice(0, 100);
  return SshConfigHostListResultSchema.parse({
    hosts,
    matchCount: matches.length,
    totalHostCount: discovered.length,
    hasMore: matches.length > hosts.length,
  });
}

/** Locates the system OpenSSH client without invoking a shell. */
export function findSystemSsh(): string | undefined {
  const candidates = [
    ...(process.platform === 'win32'
      ? [`${process.env.WINDIR ?? 'C:\\Windows'}\\System32\\OpenSSH\\ssh.exe`]
      : ['/usr/bin/ssh', '/usr/local/bin/ssh']),
    ...(process.env.PATH ?? '')
      .split(delimiter)
      .filter(Boolean)
      .map((entry) => join(entry, process.platform === 'win32' ? 'ssh.exe' : 'ssh')),
  ];
  return candidates.find((candidate) => {
    try {
      accessSync(candidate, constants.X_OK);
      return true;
    } catch {
      return false;
    }
  });
}

function parseBoolean(value: string | undefined): boolean {
  return value?.toLowerCase() === 'yes';
}

/** Parses bounded `ssh -G` output into the transport-neutral effective config contract. */
export function parseSshGOutput(stdout: string): SshResolvedConfig {
  const values = new Map<string, string[]>();
  for (const line of stdout.split(/\r?\n/)) {
    const separator = line.indexOf(' ');
    if (separator <= 0) continue;
    const key = line.slice(0, separator).toLowerCase();
    const value = line.slice(separator + 1).trim();
    const entries = values.get(key) ?? [];
    entries.push(value);
    values.set(key, entries);
  }
  const first = (key: string) => values.get(key)?.[0];
  const pathList = (key: string) =>
    (values.get(key) ?? []).flatMap(splitArguments).map(expandHomePath);
  return SshResolvedConfigSchema.parse({
    hostname: first('hostname'),
    user: first('user'),
    port: Number(first('port') ?? 22),
    identityFiles: pathList('identityfile'),
    identityAgent: first('identityagent'),
    identitiesOnly: parseBoolean(first('identitiesonly')),
    forwardAgent: parseBoolean(first('forwardagent')),
    gssapiAuthentication: parseBoolean(first('gssapiauthentication')),
    proxyCommand: first('proxycommand') === 'none' ? undefined : first('proxycommand'),
    proxyJump: first('proxyjump') === 'none' ? undefined : first('proxyjump'),
    controlMaster: first('controlmaster') ?? 'no',
    controlPath: first('controlpath') === 'none' ? undefined : first('controlpath'),
    controlPersist: first('controlpersist') ?? 'no',
    userKnownHostsFiles: pathList('userknownhostsfile'),
    globalKnownHostsFiles: pathList('globalknownhostsfile'),
    strictHostKeyChecking: first('stricthostkeychecking') ?? 'ask',
    hostKeyAlias: first('hostkeyalias') === 'none' ? undefined : first('hostkeyalias'),
  });
}

/** Uses OpenSSH itself as the authority for effective connection configuration. */
export async function resolveWithSshG(host: string): Promise<SshResolvedConfig> {
  return resolveWithSshArguments(['-G', '--', host], host);
}

/** Resolves the exact config-backed or manual argv that will be used to connect. */
export async function resolveSshTarget(target: SshTarget): Promise<SshResolvedConfig> {
  if (target.source === 'ssh-config' && !(target as SshExecutionTarget).managedIdentityFile)
    return resolveWithSshG(target.configHost ?? target.host);
  return resolveWithSshArguments(['-G', ...buildSystemSshArgs(target).slice(1)], target.host);
}

async function resolveWithSshArguments(
  args: string[],
  displayHost: string,
): Promise<SshResolvedConfig> {
  const executable = findSystemSsh();
  if (!executable)
    throw new HearthRuntimeError('SSH_CLIENT_UNAVAILABLE', 'System OpenSSH client is unavailable.');
  try {
    const { stdout } = await execFileAsync(executable, args, {
      timeout: SSH_G_TIMEOUT_MS,
      maxBuffer: MAX_CONFIG_BYTES,
      windowsHide: true,
    });
    return parseSshGOutput(stdout);
  } catch (error) {
    if (error instanceof HearthRuntimeError) throw error;
    throw new HearthRuntimeError(
      'SSH_CONFIG_RESOLUTION_FAILED',
      `Cannot resolve SSH target ${displayHost}.`,
      false,
    );
  }
}

/** Runtime-only overlay, kept out of persisted profiles and Renderer DTOs. */
export type SshExecutionTarget = SshTarget & { managedIdentityFile?: string };

export function buildSystemSshArgs(target: SshExecutionTarget): string[] {
  // Exclude unrelated agent keys so the server's authentication limit cannot hide this identity.
  const managed = target.managedIdentityFile
    ? ['-i', target.managedIdentityFile, '-o', 'IdentitiesOnly=yes']
    : [];
  if (target.source === 'ssh-config')
    return ['-tt', ...managed, '--', target.configHost ?? target.host];
  const args = ['-tt', ...managed, '-F', 'none', '-p', String(target.port), '-l', target.username];
  if (target.identityFile) args.push('-i', target.identityFile);
  if (target.identityAgent) args.push('-o', `IdentityAgent=${target.identityAgent}`);
  if (!target.managedIdentityFile && target.identitiesOnly !== undefined)
    args.push('-o', `IdentitiesOnly=${target.identitiesOnly ? 'yes' : 'no'}`);
  if (target.gssapiAuthentication !== undefined)
    args.push('-o', `GSSAPIAuthentication=${target.gssapiAuthentication ? 'yes' : 'no'}`);
  if (target.proxyCommand) args.push('-o', `ProxyCommand=${target.proxyCommand}`);
  if (target.proxyJump) args.push('-J', target.proxyJump);
  args.push('--', target.host);
  return args;
}
