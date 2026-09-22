import { afterEach, describe, expect, test } from 'bun:test';
import { execFile } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';
import { prepareLocalShellLaunch } from './terminal-shell-integration.ts';

const execFileAsync = promisify(execFile);
const temporaryDirectories: string[] = [];

afterEach(() => {
  for (const directory of temporaryDirectories.splice(0))
    rmSync(directory, { recursive: true, force: true });
});

describe.skipIf(process.platform === 'win32' || !existsSync('/bin/zsh'))(
  'zsh command boundary integration',
  () => {
    test('preserves user startup configuration and emits OSC 133 around a command', async () => {
      const root = mkdtempSync(join(tmpdir(), 'hearth-zsh-integration-'));
      temporaryDirectories.push(root);
      const home = join(root, 'home');
      const runtime = join(root, 'runtime');
      mkdirSync(home, { recursive: true });
      writeFileSync(join(home, '.zshenv'), 'export HEARTH_ZSHENV_LOADED=yes\n');
      writeFileSync(join(home, '.zshrc'), 'PROMPT="HEARTH_PROMPT> "\n');
      const launch = prepareLocalShellLaunch('/bin/zsh', runtime, {
        HOME: home,
        PATH: '/usr/bin:/bin',
        ZDOTDIR: home,
      });
      expect(launch.environment.ZDOTDIR).toBe(join(runtime, 'zsh'));
      expect(launch.commandMarkers).toBe(true);

      const { stdout } = await execFileAsync(
        '/bin/zsh',
        [
          '-d',
          '-c',
          'source "$ZDOTDIR/.zshenv"; __hearth_deferred_init; __hearth_osc133_preexec; true; __hearth_osc133_precmd; printf "loaded=%s\\n" "$HEARTH_ZSHENV_LOADED"',
        ],
        {
          cwd: home,
          env: { ...process.env, ...launch.environment },
        },
      );
      expect(stdout).toContain('loaded=yes');
      expect(stdout).toContain('\x1b]133;C\x07');
      expect(stdout).toMatch(/\x1b\]133;D;0\x07/u);
    }, 15_000);
  },
);

describe.skipIf(process.platform === 'win32' || !existsSync('/bin/bash'))(
  'bash command boundary integration',
  () => {
    test('preserves login startup configuration and emits completion at the next prompt', async () => {
      const root = mkdtempSync(join(tmpdir(), 'hearth-bash-integration-'));
      temporaryDirectories.push(root);
      const home = join(root, 'home');
      mkdirSync(home, { recursive: true });
      writeFileSync(join(home, '.bash_profile'), 'export HEARTH_BASH_PROFILE_LOADED=yes\n');
      const launch = prepareLocalShellLaunch('/bin/bash', join(root, 'runtime'), { HOME: home });

      const { stdout } = await execFileAsync(
        '/bin/bash',
        [
          '--noprofile',
          '--norc',
          '-c',
          [
            `source ${JSON.stringify(launch.args[1])}`,
            '__hearth_osc133_prompt',
            '__hearth_osc133_prompt',
            'printf "loaded=%s\\n" "$HEARTH_BASH_PROFILE_LOADED"',
          ].join('; '),
        ],
        { env: { ...process.env, HOME: home } },
      );

      expect(stdout).toContain('loaded=yes');
      expect(stdout).toContain('\x1b]133;A\x07');
      expect(stdout).toMatch(/\x1b\]133;D;0\x07/u);
    });
  },
);

describe('local shell launch integration', () => {
  test('uses shell-native startup mechanisms and leaves unknown shells markerless', () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-shell-integration-'));
    temporaryDirectories.push(root);

    const bash = prepareLocalShellLaunch('/bin/bash', root);
    expect(bash.args).toEqual(['--rcfile', join(root, 'bash', 'rcfile'), '-i']);
    expect(bash.commandMarkers).toBe(false);
    expect(existsSync(join(root, 'bash', 'rcfile'))).toBe(true);

    const fish = prepareLocalShellLaunch('/usr/local/bin/fish', root);
    expect(fish.args).toContain('-C');
    expect(fish.commandMarkers).toBe(true);
    expect(existsSync(join(root, 'fish', 'init.fish'))).toBe(true);
    expect(readFileSync(join(root, 'fish', 'init.fish'), 'utf8')).toContain(
      "printf '\\033]133;C\\007'",
    );

    const unknown = prepareLocalShellLaunch('/bin/custom-shell', root);
    expect(unknown.args).toEqual(['-l']);
    expect(unknown.commandMarkers).toBe(false);
  });

  test('prepares PowerShell and cmd without POSIX assumptions', () => {
    const root = mkdtempSync(join(tmpdir(), 'hearth-windows-shell-integration-'));
    temporaryDirectories.push(root);

    const powershell = prepareLocalShellLaunch('pwsh.exe', root, {}, 'win32');
    expect(powershell.args.slice(0, 3)).toEqual(['-NoLogo', '-NoExit', '-EncodedCommand']);
    expect(powershell.commandMarkers).toBe(true);

    const cmd = prepareLocalShellLaunch('cmd.exe', root, { PROMPT: 'ready>' }, 'win32');
    expect(cmd.environment.PROMPT).toContain('ready>');
    expect(cmd.commandMarkers).toBe(false);
  });
});
