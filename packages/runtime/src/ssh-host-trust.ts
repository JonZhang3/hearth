import { createHash, createHmac, timingSafeEqual, randomBytes } from 'node:crypto';
import { mkdir, open } from 'node:fs/promises';
import { dirname } from 'node:path';
import type { SshResolvedConfig } from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';

export type SshHostKey = { lookup: string; algorithm: string; key: string; fingerprint: string };
export type SshHostTrust = { status: 'trusted' | 'unknown'; key: SshHostKey };
const MAX_KNOWN_HOSTS_BYTES = 8 * 1024 * 1024;

/** Uses the SSH wire key itself, never an unauthenticated scan, as the confirmation identity. */
export function describeSshHostKey(config: SshResolvedConfig, bytes: Buffer): SshHostKey {
  if (bytes.length < 4 || bytes.length > 64 * 1024) throw new Error('Invalid SSH host key size.');
  const length = bytes.readUInt32BE(0);
  if (length < 1 || length > 256 || length + 4 > bytes.length)
    throw new Error('Invalid SSH host key algorithm.');
  const algorithm = bytes.subarray(4, 4 + length).toString('ascii');
  if (!/^[a-zA-Z0-9@._+-]+$/.test(algorithm)) throw new Error('Invalid SSH host key algorithm.');
  const hostname = config.hostKeyAlias ?? config.hostname;
  const lookup =
    config.hostKeyAlias || config.port === 22 ? hostname : `[${hostname}]:${config.port}`;
  return {
    lookup,
    algorithm,
    key: bytes.toString('base64'),
    fingerprint: `SHA256:${createHash('sha256').update(bytes).digest('base64').replace(/=+$/, '')}`,
  };
}

function matchesHost(pattern: string, host: string): boolean {
  if (pattern.startsWith('|1|')) {
    const [, version, salt, hash, extra] = pattern.split('|');
    if (version !== '1' || !salt || !hash || extra !== undefined) return false;
    const expected = Buffer.from(hash, 'base64');
    const actual = createHmac('sha1', Buffer.from(salt, 'base64')).update(host).digest();
    return expected.length === actual.length && timingSafeEqual(expected, actual);
  }
  const expression = pattern
    .replace(/[.+^${}()|[\]\\]/g, '\\$&')
    .replaceAll('*', '.*')
    .replaceAll('?', '.');
  return new RegExp(`^${expression}$`, 'i').test(host);
}

function matchesHosts(patterns: string, host: string): boolean {
  let included = false;
  for (const pattern of patterns.split(',')) {
    if (pattern.startsWith('!')) {
      if (matchesHost(pattern.slice(1), host)) return false;
    } else if (matchesHost(pattern, host)) included = true;
  }
  return included;
}

/** A mismatch or revocation is never converted into an unknown-key confirmation. */
export function evaluateSshHostTrust(
  key: SshHostKey,
  contents: readonly string[],
  strictPolicy: string,
): SshHostTrust {
  let matched = false;
  let trusted = false;
  let certificateAuthority = false;
  for (const content of contents) {
    for (const line of content.split(/\r?\n/)) {
      const fields = line.trim().split(/\s+/);
      if (!fields[0] || fields[0].startsWith('#')) continue;
      const marker = fields[0].startsWith('@') ? fields.shift() : undefined;
      const [hosts, algorithm, stored] = fields;
      if (!hosts || !algorithm || !stored || !matchesHosts(hosts, key.lookup)) continue;
      if (marker === '@revoked') {
        if (stored === key.key)
          throw new HearthRuntimeError('SSH_HOST_KEY_REVOKED', 'This SSH host key is revoked.');
        continue;
      }
      if (marker === '@cert-authority') {
        certificateAuthority = true;
        continue;
      }
      if (marker)
        throw new HearthRuntimeError(
          'SSH_HOST_TRUST_UNSUPPORTED',
          'The known_hosts marker requires system OpenSSH verification.',
        );
      matched = true;
      if (stored === key.key && algorithm === key.algorithm) trusted = true;
    }
  }
  if (trusted) return { status: 'trusted', key };
  if (matched)
    throw new HearthRuntimeError(
      'SSH_HOST_KEY_CHANGED',
      'The SSH host key changed. Update the trusted key independently before reconnecting.',
    );
  if (certificateAuthority || key.algorithm.includes('-cert-'))
    throw new HearthRuntimeError(
      'SSH_HOST_TRUST_UNSUPPORTED',
      'SSH host certificates require system OpenSSH verification.',
    );
  if (['yes', 'true'].includes(strictPolicy.toLowerCase()))
    throw new HearthRuntimeError(
      'SSH_HOST_KEY_REQUIRED',
      'OpenSSH policy requires a previously trusted SSH host key.',
    );
  return { status: 'unknown', key };
}

async function readKnownHosts(path: string): Promise<string> {
  if (path === 'none' || path === '/dev/null') return '';
  let file;
  try {
    file = await open(path, 'r');
    if ((await file.stat()).size > MAX_KNOWN_HOSTS_BYTES)
      throw new Error('SSH known_hosts exceeds its read limit.');
    // The post-read limit also catches a file growing between stat and read.
    const bytes = await file.readFile();
    if (bytes.length > MAX_KNOWN_HOSTS_BYTES)
      throw new Error('SSH known_hosts exceeds its read limit.');
    return bytes.toString('utf8');
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === 'ENOENT') return '';
    throw error;
  } finally {
    await file?.close();
  }
}

/** Keeps application confirmations separate from the user's OpenSSH files. */
export class SshHostTrustStore {
  private readonly path: string;
  constructor(path: string) {
    this.path = path;
  }

  async inspect(config: SshResolvedConfig, bytes: Buffer): Promise<SshHostTrust> {
    const files = [
      ...new Set([...config.userKnownHostsFiles, ...config.globalKnownHostsFiles, this.path]),
    ];
    if (files.length > 32) throw new Error('Too many SSH known_hosts files.');
    const contents = await Promise.all(files.map(readKnownHosts));
    return evaluateSshHostTrust(
      describeSshHostKey(config, bytes),
      contents,
      config.strictHostKeyChecking,
    );
  }

  async confirm(key: SshHostKey): Promise<void> {
    if (!key.lookup || /[\r\n\0\s]/.test(key.lookup)) throw new Error('Invalid SSH host lookup.');
    await mkdir(dirname(this.path), { recursive: true, mode: 0o700 });
    const salt = randomBytes(20);
    const host = `|1|${salt.toString('base64')}|${createHmac('sha1', salt).update(key.lookup).digest('base64')}`;
    const file = await open(this.path, 'a', 0o600);
    try {
      await file.chmod(0o600);
      await file.writeFile(`${host} ${key.algorithm} ${key.key}\n`);
      await file.sync();
    } finally {
      await file.close();
    }
  }
}
