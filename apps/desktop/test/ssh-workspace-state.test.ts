import { beforeEach, expect, test } from 'bun:test';
import { SshConnectionEventSchema } from '@hearth/contracts';
import {
  isSshWorkspaceError,
  useSshWorkspaceState,
  withSshAuthentication,
} from '../src/renderer/store/ssh-workspace-state';

beforeEach(() =>
  useSshWorkspaceState.setState({ connections: {}, workspaceErrors: {}, authenticationHosts: {} }),
);

test('explicit host authentication is scoped to operation completion and failure', async () => {
  await withSshAuthentication('host-b', async () => {
    expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({ 'host-b': 1 });
  });
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
  await expect(
    withSshAuthentication('host-b', async () => {
      throw new Error('Authentication cancelled');
    }),
  ).rejects.toThrow('Authentication cancelled');
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
});

test('concurrent explicit operations retain authentication until the last owner settles', async () => {
  let finish!: () => void;
  const waiting = withSshAuthentication(
    'host-b',
    () =>
      new Promise<void>((resolve) => {
        finish = resolve;
      }),
  );
  await withSshAuthentication('host-b', async () => {
    expect(useSshWorkspaceState.getState().authenticationHosts['host-b']).toBe(2);
  });
  expect(useSshWorkspaceState.getState().authenticationHosts['host-b']).toBe(1);
  finish();
  await waiting;
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
});

test('multi-host authentication deduplicates hosts and preserves concurrent owners on failure', async () => {
  await withSshAuthentication('host-a', async () => {
    await expect(
      withSshAuthentication(['host-a', 'host-b', 'host-b'], async () => {
        expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({
          'host-a': 2,
          'host-b': 1,
        });
        throw new Error('Authentication cancelled');
      }),
    ).rejects.toThrow('Authentication cancelled');
    expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({ 'host-a': 1 });
  });
  expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
});

test('local archive operations grant no SSH authentication permission', async () => {
  expect(
    await withSshAuthentication([], async () => {
      expect(useSshWorkspaceState.getState().authenticationHosts).toEqual({});
      return 'local archives';
    }),
  ).toBe('local archives');
});

function report(workspaceId: string, connectionProfileId = 'host-a') {
  useSshWorkspaceState.getState().receive(
    SshConnectionEventSchema.parse({
      type: 'ssh.workspace.status',
      workspaceId,
      connectionProfileId,
      error: { code: 'REMOTE_SETUP_FAILED', message: 'Relay dependencies unavailable.' },
    }),
  );
}

test('host failures retain the owning Workspace and clear only on its recovery', () => {
  report('a');
  report('b', 'host-b');
  useSshWorkspaceState.getState().receive(
    SshConnectionEventSchema.parse({
      type: 'ssh.workspace.status',
      workspaceId: 'a',
      connectionProfileId: 'host-a',
      error: null,
    }),
  );
  expect(Object.keys(useSshWorkspaceState.getState().workspaceErrors)).toEqual(['b']);
});

test('reconnection clears stale errors only for the recovered host', () => {
  report('a');
  report('b', 'host-b');
  useSshWorkspaceState.getState().receive(
    SshConnectionEventSchema.parse({
      type: 'ssh.connection',
      state: {
        connectionProfileId: 'host-a',
        generation: '11111111-1111-4111-8111-111111111111',
        status: 'connected',
      },
    }),
  );
  expect(Object.keys(useSshWorkspaceState.getState().workspaceErrors)).toEqual(['b']);
});

test('the content banner suppresses SSH errors but retains ordinary operation failures', () => {
  expect(
    isSshWorkspaceError(
      'Error invoking remote method: RuntimeRequestError: SSH_CONNECTION_LOST: Closed.',
    ),
  ).toBe(true);
  expect(isSshWorkspaceError('REMOTE_SETUP_FAILED: Dependencies unavailable.')).toBe(true);
  expect(isSshWorkspaceError('GIT_COMMAND_FAILED: Merge conflict.')).toBe(false);
  expect(isSshWorkspaceError('FILE_NOT_FOUND: Missing file.')).toBe(false);
  expect(isSshWorkspaceError(undefined)).toBe(false);
});

test('authentication failures without an SSH-prefixed code still belong to the host status', () => {
  useSshWorkspaceState.getState().receive(
    SshConnectionEventSchema.parse({
      type: 'ssh.connection',
      state: {
        connectionProfileId: 'host-a',
        generation: '11111111-1111-4111-8111-111111111111',
        status: 'error',
        error: { code: 'RUNTIME_INTERNAL_ERROR', message: 'Connection refused.' },
      },
    }),
  );
  expect(
    isSshWorkspaceError('RuntimeRequestError: RUNTIME_INTERNAL_ERROR: Connection refused.'),
  ).toBe(true);
});

test('relay checks stay on the affected Workspace row and settle after failure', () => {
  const reportStatus = (checking: boolean, error: { code: string; message: string } | null) =>
    useSshWorkspaceState.getState().receive(
      SshConnectionEventSchema.parse({
        type: 'ssh.workspace.status',
        workspaceId: 'remote-a',
        connectionProfileId: 'host-a',
        checking,
        error,
      }),
    );
  reportStatus(true, null);
  expect(useSshWorkspaceState.getState().checkingWorkspaces).toEqual({ 'remote-a': true });
  reportStatus(false, {
    code: 'REMOTE_SERVICE_UNRESPONSIVE',
    message: 'Existing sessions preserved.',
  });
  expect(useSshWorkspaceState.getState().checkingWorkspaces).toEqual({});
  expect(useSshWorkspaceState.getState().workspaceErrors['remote-a']?.error.code).toBe(
    'REMOTE_SERVICE_UNRESPONSIVE',
  );
  reportStatus(false, null);
  expect(useSshWorkspaceState.getState().workspaceErrors).toEqual({});
});
