import { describe, expect, test } from 'bun:test';
import { execFileSync, spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdtempSync,
  mkdirSync,
  readFileSync,
  writeFileSync,
  rmSync,
  statSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { exclusiveIdentityConfig } from './ssh-passwordless-verification.ts';
import {
  unixAuthorizationScript,
  windowsAuthorizationScript,
  remoteUnixAuthorizationCommand,
  remoteWindowsAuthorizationCommand,
} from './ssh-passwordless-scripts.ts';
import { buildSystemSshArgs } from './ssh-config.ts';
import { SshTargetSchema } from '@hearth/contracts';

const key =
  'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKVNZVkBN46QYLTRqrwDoQLLejjblmdB7lKmrwdWFmXH hearth-ssh:00000000-0000-4000-8000-000000000001';

describe('SSH public key ownership', () => {
  test('retry and revoke keep the recorded authorization path when HOME changes', () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-key-home-'));
    const originalHome = join(root, 'original');
    const changedHome = join(root, 'changed');
    mkdirSync(originalHome);
    mkdirSync(changedHome);
    const execute = (action: 'locate' | 'install' | 'revoke', home: string, path = '') =>
      spawnSync('/bin/sh', ['-c', unixAuthorizationScript(action)], {
        env: { ...process.env, HOME: home },
        input: `${key}\n${path}\n`,
        encoding: 'utf8',
      });
    try {
      const located = execute('locate', originalHome);
      expect(located.status).toBe(0);
      expect(located.stdout).toContain(
        `HEARTH_KEY_PATH:${join(originalHome, '.ssh', 'authorized_keys')}`,
      );
      expect(existsSync(join(originalHome, '.ssh'))).toBe(false);
      const installed = execute('install', originalHome);
      expect(installed.status).toBe(0);
      const path = /^HEARTH_KEY_PATH:(.+)$/m.exec(installed.stdout)![1]!;
      const retry = execute('install', changedHome, path);
      expect(retry.status).toBe(0);
      expect(retry.stdout).toContain(`HEARTH_KEY_PATH:${path}`);
      expect(readFileSync(path, 'utf8').split('hearth-ssh:')).toHaveLength(2);
      expect(existsSync(join(changedHome, '.ssh'))).toBe(false);
      expect(execute('revoke', changedHome, path).status).toBe(0);
      expect(readFileSync(path, 'utf8')).not.toContain(key);
      expect(execute('install', changedHome, '/invalid/path').status).toBe(66);
      expect(existsSync(join(changedHome, '.ssh'))).toBe(false);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  test('repairs missing newline, avoids duplicates, and preserves unrelated keys and permissions on revoke', () => {
    const home = mkdtempSync(join(tmpdir(), 'hearth-authorized-'));
    const file = join(home, '.ssh', 'authorized_keys');
    try {
      mkdirSync(join(home, '.ssh'));
      const other = '# existing comment\nssh-ed25519 BBBB another-user';
      writeFileSync(file, other, { mode: 0o640 });
      const execute = (action: 'install' | 'revoke') =>
        spawnSync('/bin/sh', ['-c', unixAuthorizationScript(action)], {
          env: { ...process.env, HOME: home },
          input: key + '\n',
          encoding: 'utf8',
        });
      expect(execute('install').status).toBe(0);
      expect(readFileSync(file, 'utf8')).toContain(other + '\n');
      expect(execute('install').status).toBe(0);
      expect(readFileSync(file, 'utf8').split('hearth-ssh:')).toHaveLength(2);
      expect(execute('revoke').status).toBe(0);
      expect(readFileSync(file, 'utf8')).toContain(other);
      expect(readFileSync(file, 'utf8')).not.toContain('hearth-ssh:');
      expect(statSync(file).mode & 0o777).toBe(0o600);
      expect(execute('revoke').status).toBe(0);
    } finally {
      rmSync(home, { recursive: true, force: true });
    }
  });

  test('the remote shell wrapper recovers a stale lock and supports csh when available', () => {
    const home = mkdtempSync(join(tmpdir(), 'hearth-key-csh-'));
    try {
      mkdirSync(join(home, '.ssh', '.hearth-authorized-keys.lock'), { recursive: true });
      writeFileSync(join(home, '.ssh', '.hearth-authorized-keys.lock', 'owner'), '2147483647\n');
      const script = unixAuthorizationScript('install');
      expect(script).not.toContain('!');
      const shell = existsSync('/bin/csh') ? '/bin/csh' : '/bin/sh';
      const result = spawnSync(shell, ['-f', '-c', remoteUnixAuthorizationCommand(script)], {
        env: { ...process.env, HOME: home },
        input: key + '\n',
        encoding: 'utf8',
      });
      if (result.status) throw new Error(result.stderr);
      expect(result.status).toBe(0);
      expect(result.stdout).toContain('HEARTH_KEY_INSERTED');
    } finally {
      rmSync(home, { recursive: true, force: true });
    }
  });

  test('refuses to claim an existing untagged key or overwrite a competing writer', () => {
    const home = mkdtempSync(join(tmpdir(), 'hearth-authorized-'));
    const file = join(home, '.ssh', 'authorized_keys');
    try {
      mkdirSync(join(home, '.ssh'));
      const untagged = key.replace(/ hearth-ssh:.*/, ' existing-owner');
      writeFileSync(file, untagged);
      const result = spawnSync('/bin/sh', ['-c', unixAuthorizationScript('install')], {
        env: { ...process.env, HOME: home },
        input: key + '\n',
      });
      expect(result.status).toBe(67);
      expect(readFileSync(file, 'utf8')).toBe(untagged);
      mkdirSync(join(home, '.ssh', '.hearth-authorized-keys.lock'));
      expect(
        spawnSync('/bin/sh', ['-c', unixAuthorizationScript('revoke')], {
          env: { ...process.env, HOME: home },
          input: key + '\n',
        }).status,
      ).toBe(75);
      expect(readFileSync(file, 'utf8')).toBe(untagged);
    } finally {
      rmSync(home, { recursive: true, force: true });
    }
  });
});

describe('exclusive dedicated-key verification', () => {
  test('the generated file is accepted by OpenSSH and excludes other keys, Agent, passwords, and old connections', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-verify-'));
    const file = join(directory, 'verification.config');
    try {
      const original = execFileSync('/usr/bin/ssh', ['-G', '-F', 'none', 'example.test'], {
        encoding: 'utf8',
      });
      const configured = exclusiveIdentityConfig(
        original + '\nidentityfile /tmp/other-key\ncertificatefile /tmp/other-cert\n',
        '/tmp/dedicated key',
        '/usr/bin/ssh',
      );
      writeFileSync(file, configured);
      const resolved = execFileSync('/usr/bin/ssh', ['-G', '-F', file, 'example.test'], {
        encoding: 'utf8',
      });
      expect(resolved.match(/^identityfile .+$/gm)).toEqual(['identityfile /tmp/dedicated key']);
      expect(resolved).toContain('identityagent none');
      expect(resolved).toContain('passwordauthentication no');
      expect(resolved).toContain('kbdinteractiveauthentication no');
      expect(configured).toContain('ControlPath none');
      expect(resolved).not.toMatch(/^controlpath (?!none).+$/m);
      expect(resolved).toContain('preferredauthentications publickey');
      expect(resolved).not.toContain('/tmp/other-key');
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('jump hosts keep independent system configuration rather than inheriting the final host key', () => {
    const config = exclusiveIdentityConfig(
      'hostname final.test\nuser jon\nproxyjump first,user@[::1]:2222\nidentityfile /tmp/old\n',
      '/tmp/key',
      '/usr/bin/ssh',
    );
    expect(config).toContain(
      "ProxyCommand '/usr/bin/ssh' '-W' '%h:%p' '-J' 'first' '-l' 'user' '-p' '2222' '--' '::1'",
    );
    expect(config).not.toContain('proxyjump ');
    expect(config).not.toContain('/tmp/old');
  });

  test('manual and imported connection arguments both apply the same Runtime-only identity', () => {
    const target = SshTargetSchema.parse({
      id: 'host',
      source: 'manual',
      host: 'host.test',
      port: 22,
      username: 'jon',
      label: 'Host',
      createdAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
      identityFile: '/tmp/user-key',
    });
    expect(
      buildSystemSshArgs({ ...target, managedIdentityFile: '/tmp/managed-key' }).slice(0, 3),
    ).toEqual(['-tt', '-i', '/tmp/managed-key']);
    expect(
      buildSystemSshArgs({
        ...target,
        source: 'ssh-config',
        configHost: 'alias',
        managedIdentityFile: '/tmp/managed-key',
      }),
    ).toEqual(['-tt', '-i', '/tmp/managed-key', '-o', 'IdentitiesOnly=yes', '--', 'alias']);
    const restricted = buildSystemSshArgs({
      ...target,
      managedIdentityFile: '/tmp/managed-key',
      identitiesOnly: false,
    });
    expect(restricted).toContain('IdentitiesOnly=yes');
    expect(restricted).not.toContain('IdentitiesOnly=no');
    expect(buildSystemSshArgs({ ...target, identitiesOnly: false })).toContain('IdentitiesOnly=no');
    expect(windowsAuthorizationScript('install')).toContain('administrators_authorized_keys');
    expect(windowsAuthorizationScript('install')).toContain('if ($recordedFile) {');
    expect(
      remoteWindowsAuthorizationCommand(windowsAuthorizationScript('install')).length,
    ).toBeLessThan(8191);
    expect(
      remoteWindowsAuthorizationCommand(windowsAuthorizationScript('revoke')).length,
    ).toBeLessThan(8191);
  });
});
