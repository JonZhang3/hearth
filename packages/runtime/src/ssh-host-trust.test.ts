import { expect, test } from 'bun:test';
import { createHmac } from 'node:crypto';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { SshResolvedConfigSchema } from '@hearth/contracts';
import { describeSshHostKey, evaluateSshHostTrust, SshHostTrustStore } from './ssh-host-trust.ts';

const config = SshResolvedConfigSchema.parse({
  hostname: 'server.test',
  port: 2222,
  identityFiles: [],
  identitiesOnly: false,
  forwardAgent: false,
  controlMaster: 'no',
  controlPersist: 'no',
  userKnownHostsFiles: [],
  globalKnownHostsFiles: [],
  strictHostKeyChecking: 'ask',
});
const algorithm = Buffer.from('ssh-ed25519');
const bytes = Buffer.concat([
  Buffer.from([0, 0, 0, algorithm.length]),
  algorithm,
  Buffer.alloc(32, 1),
]);
const key = describeSshHostKey(config, bytes);

test('SSH trust distinguishes exact, changed, revoked, unknown and strict policy', () => {
  expect(key.lookup).toBe('[server.test]:2222');
  expect(evaluateSshHostTrust(key, [], 'ask').status).toBe('unknown');
  expect(() => evaluateSshHostTrust(key, [], 'yes')).toThrow('previously trusted');
  expect(
    evaluateSshHostTrust(key, [`${key.lookup} ${key.algorithm} ${key.key}`], 'yes').status,
  ).toBe('trusted');
  expect(() => evaluateSshHostTrust(key, [`${key.lookup} ${key.algorithm} AAAA`], 'no')).toThrow(
    'changed',
  );
  expect(() =>
    evaluateSshHostTrust(
      key,
      [
        `${key.lookup} ${key.algorithm} ${key.key}`,
        `@revoked ${key.lookup} ${key.algorithm} ${key.key}`,
      ],
      'ask',
    ),
  ).toThrow('revoked');
});

test('hashed and negated host entries retain their known_hosts matching semantics', () => {
  const salt = Buffer.alloc(20, 8);
  const hash = createHmac('sha1', salt).update(key.lookup).digest('base64');
  expect(
    evaluateSshHostTrust(
      key,
      [`|1|${salt.toString('base64')}|${hash} ${key.algorithm} ${key.key}`],
      'ask',
    ).status,
  ).toBe('trusted');
  expect(
    evaluateSshHostTrust(key, [`*,!${key.lookup} ${key.algorithm} ${key.key}`], 'ask').status,
  ).toBe('unknown');
  expect(
    evaluateSshHostTrust(key, [`[*.test]:2222 ${key.algorithm} ${key.key}`], 'ask').status,
  ).toBe('trusted');
  expect(() => evaluateSshHostTrust(key, [`@cert-authority * ssh-ed25519 AAAA`], 'ask')).toThrow(
    'certificates',
  );
});

test('confirmed handshake keys persist privately and never override a revoked user key', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'hearth-ssh-trust-'));
  try {
    const store = new SshHostTrustStore(join(directory, 'private', 'known_hosts'));
    await store.confirm(key);
    expect((await store.inspect(config, bytes)).status).toBe('trusted');
    const revoked = join(directory, 'known_hosts');
    await writeFile(revoked, `@revoked ${key.lookup} ${key.algorithm} ${key.key}\n`);
    await expect(
      store.inspect({ ...config, globalKnownHostsFiles: [revoked] }, bytes),
    ).rejects.toThrow('revoked');
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});
