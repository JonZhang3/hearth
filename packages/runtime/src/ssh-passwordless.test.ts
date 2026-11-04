import { describe, expect, test } from 'bun:test';
import { spawnSync } from 'node:child_process';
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

import { unixAuthorizationScript } from './ssh-passwordless-scripts.ts';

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
