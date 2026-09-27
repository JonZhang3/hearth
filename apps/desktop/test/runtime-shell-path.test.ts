import { describe, expect, test } from 'bun:test';
import { resolveRuntimeShellPath } from '../src/runtime-shell-path';

describe('Runtime shell PATH', () => {
  test('keeps the inherited PATH on Windows without starting a shell', async () => {
    let invoked = false;
    const path = await resolveRuntimeShellPath({
      platform: 'win32',
      environment: { PATH: 'C:\\Windows\\System32' },
      runShell: async () => {
        invoked = true;
        return '';
      },
    });

    expect(path).toBe('C:\\Windows\\System32');
    expect(invoked).toBeFalse();
  });

  test('extracts PATH after noisy interactive shell startup output', async () => {
    const calls: Array<{ shell: string; args: string[] }> = [];
    const path = await resolveRuntimeShellPath({
      platform: 'darwin',
      environment: { PATH: '/usr/bin:/bin', SHELL: '/bin/zsh' },
      runShell: async (shell, args) => {
        calls.push({ shell, args });
        return 'welcome\n__HEARTH_LOGIN_SHELL_PATH__/opt/homebrew/bin:/Users/test/.local/bin:/usr/bin\0';
      },
    });

    expect(path).toBe('/opt/homebrew/bin:/Users/test/.local/bin:/usr/bin');
    expect(calls).toEqual([
      {
        shell: '/bin/zsh',
        args: ['-l', '-i', '-c', `/usr/bin/printf '__HEARTH_LOGIN_SHELL_PATH__%s\\0' "$PATH"`],
      },
    ]);
  });

  test('falls back when shell probing fails or returns malformed output', async () => {
    const environment = { PATH: '/usr/bin:/bin', SHELL: 'relative-shell' };
    expect(
      await resolveRuntimeShellPath({
        platform: 'darwin',
        environment,
        runShell: async () => 'missing marker',
      }),
    ).toBe(environment.PATH);
    expect(
      await resolveRuntimeShellPath({
        platform: 'darwin',
        environment,
        runShell: async () => {
          throw new Error('shell failed');
        },
      }),
    ).toBe(environment.PATH);
  });
});
