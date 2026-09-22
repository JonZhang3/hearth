import { describe, expect, test } from 'bun:test';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { SshTargetSchema, type SshTarget } from '@hearth/contracts';
import {
  buildSystemSshArgs,
  discoverSshConfigHosts,
  listSshConfigHosts,
  parseSshGOutput,
} from './ssh-config';
import { SshTargetManager } from './ssh-target-manager.ts';
import type { RuntimeStorage } from './storage.ts';

describe('OpenSSH configuration', () => {
  test('discovers bounded named hosts through relative Includes and ignores wildcard entries', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-ssh-config-'));
    try {
      mkdirSync(join(directory, 'conf.d'));
      writeFileSync(
        join(directory, 'config'),
        'Include conf.d/*.conf\nHost root\n  HostName root.example\n',
      );
      writeFileSync(
        join(directory, 'conf.d', 'hosts.conf'),
        [
          'Include ../config',
          'Host jump',
          '  HostName jump.example',
          '  User deploy',
          '  Port 2222',
          '  IdentityFile ~/.ssh/test_key',
          '  ProxyJump gateway',
          'Host *.internal !blocked.internal',
          '  User ignored',
          ...Array.from({ length: 105 }, (_, index) => `Host host-${index}`),
        ].join('\n'),
      );

      const result = listSshConfigHosts([], '', join(directory, 'config'));
      expect(result.totalHostCount).toBe(107);
      expect(result.hosts).toHaveLength(100);
      expect(result.hasMore).toBeTrue();
      expect(result.hosts.find(({ alias }) => alias === 'jump')).toMatchObject({
        hostname: 'jump.example',
        username: 'deploy',
        port: 2222,
        proxyJump: 'gateway',
      });
      expect(result.hosts.some(({ alias }) => alias.includes('*'))).toBeFalse();

      const discovered = discoverSshConfigHosts([], join(directory, 'config'));
      expect(discovered).toHaveLength(107);
      expect(discovered.some(({ alias }) => alias === 'host-104')).toBeTrue();

      let targets: SshTarget[] = [];
      const storage = {
        listSshTargets: () => targets,
        saveSshTarget: (target: SshTarget) => {
          targets = [...targets.filter(({ id }) => id !== target.id), target];
          return target;
        },
      } as unknown as RuntimeStorage;
      const manager = new SshTargetManager(storage, join(directory, 'config'));
      expect(manager.importConfig(['host-104'])).toHaveLength(1);
      expect(targets[0]?.configHost).toBe('host-104');
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('parses effective ssh -G values including path lists', () => {
    const resolved = parseSshGOutput(
      [
        'hostname server.example',
        'user deploy',
        'port 2200',
        'identityfile ~/.ssh/id_one',
        'identityfile ~/.ssh/id_two',
        'identityagent /tmp/agent.sock',
        'identitiesonly yes',
        'forwardagent no',
        'gssapiauthentication yes',
        'proxycommand none',
        'proxyjump gateway',
        'controlmaster auto',
        'controlpath ~/.ssh/control',
        'controlpersist 60',
        'userknownhostsfile ~/.ssh/known_hosts ~/.ssh/known_hosts2',
        'globalknownhostsfile /etc/ssh/ssh_known_hosts',
        'stricthostkeychecking ask',
      ].join('\n'),
    );
    expect(resolved).toMatchObject({
      hostname: 'server.example',
      user: 'deploy',
      port: 2200,
      identitiesOnly: true,
      forwardAgent: false,
      gssapiAuthentication: true,
      proxyJump: 'gateway',
      controlMaster: 'auto',
      strictHostKeyChecking: 'ask',
    });
    expect(resolved.identityFiles).toHaveLength(2);
    expect(resolved.userKnownHostsFiles).toHaveLength(2);
  });

  test('builds manual targets as argv without a shell command string', () => {
    const target = SshTargetSchema.parse({
      id: 'target-1',
      label: 'Manual',
      source: 'manual',
      configHost: 'ignored',
      host: '-host.example',
      port: 2222,
      username: 'user name',
      identityFile: '/tmp/key name',
      identitiesOnly: true,
      proxyCommand: 'nc proxy.example 22',
      proxyJump: 'jump.example',
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    });
    expect(buildSystemSshArgs(target)).toEqual([
      '-tt',
      '-F',
      'none',
      '-p',
      '2222',
      '-l',
      'user name',
      '-i',
      '/tmp/key name',
      '-o',
      'IdentitiesOnly=yes',
      '-o',
      'ProxyCommand=nc proxy.example 22',
      '-J',
      'jump.example',
      '--',
      '-host.example',
    ]);
  });
});
