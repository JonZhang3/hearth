import { beforeEach, expect, test } from 'bun:test';

import {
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
