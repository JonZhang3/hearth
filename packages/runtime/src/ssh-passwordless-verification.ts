import { execFile } from 'node:child_process';
import { writeFile } from 'node:fs/promises';
import { promisify } from 'node:util';
import type { SshTarget } from '@hearth/contracts';
import { buildSystemSshArgs, findSystemSsh } from './ssh-config.ts';
import { HearthRuntimeError } from './errors.ts';

const execFileAsync = promisify(execFile);
const excluded = new Set([
  'identityfile',
  'certificatefile',
  'identityagent',
  'identitiesonly',
  'pubkeyauthentication',
  'passwordauthentication',
  'kbdinteractiveauthentication',
  'challengeresponseauthentication',
  'preferredauthentications',
  'gssapiauthentication',
  'hostbasedauthentication',
  'controlmaster',
  'controlpath',
  'controlpersist',
  'remotecommand',
  'requesttty',
  'localforward',
  'remoteforward',
  'dynamicforward',
  'forwardagent',
  'sessiontype',
  'stdinnull',
  'forkafterauthentication',
  'addkeystoagent',
  'clearallforwardings',
  'proxyjump',
  'proxycommand',
]);

function shellQuote(value: string): string {
  return process.platform === 'win32'
    ? `"${value.replaceAll('"', '\\"')}"`
    : `'${value.replaceAll("'", "'\\''")}'`;
}

/** Keeps jump-host authentication in the user's config while isolating the final host's key. */
export function exclusiveIdentityConfig(
  output: string,
  identityPath: string,
  executable: string,
): string {
  const lines = output.split(/\r?\n/).filter(Boolean);
  const fields = new Map(
    lines.map((line) => {
      const index = line.indexOf(' ');
      return [line.slice(0, index).toLowerCase(), line.slice(index + 1)];
    }),
  );
  const kept = lines.filter((line) => !excluded.has(line.split(' ')[0]!.toLowerCase()));
  const proxy = fields.get('proxycommand');
  const jumps = fields.get('proxyjump');
  if (proxy && proxy !== 'none') kept.push(`ProxyCommand ${proxy}`);
  else if (jumps && jumps !== 'none') {
    const chain = jumps.split(',');
    const last = chain.pop()!;
    const match = /^(?:(.*?)@)?(\[[^\]]+\]|[^:]+)(?::(\d+))?$/.exec(last);
    if (!match) throw new HearthRuntimeError('SSH_CONFIG_RESOLUTION_FAILED', 'Invalid jump host.');
    const args = [executable, '-W', '%h:%p'];
    if (chain.length) args.push('-J', chain.join(','));
    if (match[1]) args.push('-l', match[1]);
    if (match[3]) args.push('-p', match[3]);
    args.push('--', match[2]!.replace(/^\[|\]$/g, ''));
    kept.push(`ProxyCommand ${args.map(shellQuote).join(' ')}`);
  }
  kept.push(
    `IdentityFile "${identityPath.replaceAll('\\', '/').replaceAll('"', '\\"')}"`,
    'CertificateFile none',
    'IdentityAgent none',
    'IdentitiesOnly yes',
    'PubkeyAuthentication yes',
    'PasswordAuthentication no',
    'KbdInteractiveAuthentication no',
    'GSSAPIAuthentication no',
    'HostbasedAuthentication no',
    'PreferredAuthentications publickey',
    'ForwardAgent no',
    'ControlMaster no',
    'ControlPath none',
    'ControlPersist no',
    'RequestTTY no',
    'SessionType default',
    'StdinNull no',
    'ForkAfterAuthentication no',
    'AddKeysToAgent no',
    'ClearAllForwardings yes',
  );
  return kept.join('\n') + '\n';
}

/** Expands every OpenSSH option, not just the smaller runtime DTO, before removing alternative keys. */
export async function writeExclusiveIdentityConfig(
  target: SshTarget,
  identityPath: string,
  configPath: string,
  signal: AbortSignal,
): Promise<void> {
  const executable = findSystemSsh();
  if (!executable)
    throw new HearthRuntimeError('SSH_CLIENT_UNAVAILABLE', 'System OpenSSH is unavailable.');
  const { stdout } = await execFileAsync(
    executable,
    ['-G', ...buildSystemSshArgs(target).slice(1)],
    {
      signal,
      timeout: 15_000,
      maxBuffer: 1024 * 1024,
      windowsHide: true,
    },
  );
  await writeFile(configPath, exclusiveIdentityConfig(stdout, identityPath, executable), {
    mode: 0o600,
  });
}
