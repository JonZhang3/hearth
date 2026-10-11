import { afterEach, expect, test } from 'bun:test';
import type { SshConnectionEvent, SshPasswordlessAuthorization } from '@hearth/contracts';
import { runSshPasswordlessOperation } from '../src/renderer/features/settings/ssh-passwordless-operation';
import { selectSshPasswordlessStatus } from '../src/renderer/features/settings/ssh-passwordless-status';
import { useSshWorkspaceState } from '../src/renderer/store/ssh-workspace-state';

const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
afterEach(() => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow);
  else Reflect.deleteProperty(globalThis, 'window');
  useSshWorkspaceState.setState({ authenticationHosts: {} });
});
const operationId = '00000000-0000-4000-8000-000000000001';
const authorization = (
  status: SshPasswordlessAuthorization['status'],
  id = operationId,
): SshPasswordlessAuthorization => ({
  id,
  operationId: id,
  connectionProfileId: 'host' as SshPasswordlessAuthorization['connectionProfileId'],
  host: 'host.test',
  port: 22,
  username: 'jon',
  status,
  enabled: status === 'configured',
  remoteMayContainKey: true,
});
function bridge(start: () => Promise<{ operationId: string }>) {
  const listeners = new Set<(event: SshConnectionEvent) => void>();
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      hearth: {
        sshTargets: {
          startPasswordless: start,
          cancelPasswordless: async () => null,
          onConnectionEvent: (listener: (event: SshConnectionEvent) => void) => {
            listeners.add(listener);
            return () => listeners.delete(listener);
          },
        },
      },
    },
  });
  return {
    listeners,
    publish: (authorizations: SshPasswordlessAuthorization[]) => {
      for (const listener of listeners)
        listener({ type: 'ssh.passwordless', operationId, authorizations });
    },
  };
}

test('a reused authorization controls the badge ahead of a newer disabled destination', () => {
  const reused = { ...authorization('configured'), host: 'a.test' };
  const newer = {
    ...authorization('disabled', '00000000-0000-4000-8000-000000000002'),
    host: 'b.test',
  };
  expect(selectSshPasswordlessStatus([reused, newer], 'host')).toBe(reused);
  for (const status of ['configuring', 'revoking'] as const) {
    const pending = { ...reused, status, enabled: false };
    expect(selectSshPasswordlessStatus([pending, newer], 'host')).toBe(pending);
    expect(selectSshPasswordlessStatus([pending, authorization('configured')], 'host')).toBe(
      pending,
    );
  }
  const failed = { ...reused, status: 'failed' as const, enabled: false };
  expect(selectSshPasswordlessStatus([newer, failed], 'host')).toBe(failed);
  expect(selectSshPasswordlessStatus([reused, newer], 'another-host')).toBeUndefined();
});

test('keeps authentication permission through a long operation and ignores failures from older authorizations', async () => {
  const fixture = bridge(async () => ({ operationId }));
  let started!: () => void;
  const ready = new Promise<void>((resolve) => {
    started = resolve;
  });
  const task = runSshPasswordlessOperation(
    { id: 'host' as SshPasswordlessAuthorization['connectionProfileId'], action: 'configure' },
    started,
  );
  await ready;
  expect(useSshWorkspaceState.getState().authenticationHosts.host).toBe(1);
  const older = authorization('failed', '00000000-0000-4000-8000-000000000002');
  older.error = { code: 'SSH_FAILED', message: 'old failure' };
  fixture.publish([older, authorization('configured')]);
  await task;
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
  expect(fixture.listeners.size).toBe(0);
});

test('handles completion before the start RPC returns and successful revocation with no remaining record', async () => {
  let fixture: ReturnType<typeof bridge>;
  fixture = bridge(async () => {
    fixture.publish([]);
    return { operationId };
  });
  await runSshPasswordlessOperation(
    {
      id: 'host' as SshPasswordlessAuthorization['connectionProfileId'],
      action: 'revoke',
      authorizationId: operationId,
    },
    () => undefined,
  );
  expect(fixture.listeners.size).toBe(0);
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
});

test('propagates the owning operation failure and releases its permission and event subscription', async () => {
  let fixture: ReturnType<typeof bridge>;
  fixture = bridge(async () => {
    const failed = authorization('failed');
    failed.error = { code: 'SSH_PASSWORDLESS_CANCELED', message: 'operation canceled' };
    fixture.publish([failed]);
    return { operationId };
  });
  await expect(
    runSshPasswordlessOperation(
      { id: 'host' as SshPasswordlessAuthorization['connectionProfileId'], action: 'configure' },
      () => undefined,
    ),
  ).rejects.toThrow('operation canceled');
  expect(fixture.listeners.size).toBe(0);
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
});

test('a failed start does not leave background authentication enabled', async () => {
  const fixture = bridge(async () => {
    throw new Error('SSH_PASSWORDLESS_BUSY');
  });
  await expect(
    runSshPasswordlessOperation(
      { id: 'host' as SshPasswordlessAuthorization['connectionProfileId'], action: 'configure' },
      () => undefined,
    ),
  ).rejects.toThrow('SSH_PASSWORDLESS_BUSY');
  expect(fixture.listeners.size).toBe(0);
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
});
