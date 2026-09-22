import { describe, expect, test } from 'bun:test';

import {
  describeTerminalApplication,
  parseDesktopApplicationName,
  sanitizeApplicationName,
  type TerminalApplicationIdentityDependencies,
} from '../src/main/terminal-application-identity';

describe('Terminal application identity', () => {
  test('uses the localized Linux Desktop Entry name', () => {
    const contents = [
      '[Desktop Entry]',
      'Type=Application',
      'Name=Editor',
      'Name[zh_CN]=编辑器',
    ].join('\n');

    expect(parseDesktopApplicationName(contents, 'zh-CN')).toBe('编辑器');
    expect(parseDesktopApplicationName(contents, 'fr-FR')).toBe('Editor');
  });

  test('rejects non-application or hidden Desktop Entries', () => {
    expect(
      parseDesktopApplicationName('[Desktop Entry]\nType=Link\nName=Link', 'en-US'),
    ).toBeUndefined();
    expect(
      parseDesktopApplicationName(
        '[Desktop Entry]\nType=Application\nHidden=true\nName=Hidden',
        'en-US',
      ),
    ).toBeUndefined();
  });

  test('sanitizes application metadata before native display', () => {
    expect(sanitizeApplicationName('  Safe\u0000\nName  ')).toBe('SafeName');
    expect(sanitizeApplicationName('x'.repeat(200))).toHaveLength(128);
  });

  test('reads a macOS bundle name and icon from platform-owned sources', async () => {
    const dependencies = createDependencies('darwin', {
      runCommand: async (command) => (command.endsWith('/mdls') ? 'Editor.app\n' : ''),
      readIcon: async () => 'mac-icon',
    });

    await expect(
      describeTerminalApplication(
        {
          absolutePath: '/Applications/Editor.app',
          kind: 'directory',
          mode: 0o040755,
        },
        dependencies,
      ),
    ).resolves.toEqual({ name: 'Editor', icon: 'mac-icon' });
  });

  test('passes a Windows application path as a separate PowerShell argument', async () => {
    const invocations: Array<{ command: string; args: readonly string[] }> = [];
    const applicationPath = "C:\\Apps\\Editor'; Remove-Item C:\\*.exe";
    const dependencies = createDependencies('win32', {
      runCommand: async (command, args) => {
        invocations.push({ command, args });
        return 'System Editor';
      },
    });

    const identity = await describeTerminalApplication(
      {
        absolutePath: `${applicationPath}.exe`,
        kind: 'file',
        mode: 0o100644,
      },
      dependencies,
    );

    expect(identity?.name).toBe('System Editor');
    expect(invocations[0]?.command).toBe('powershell.exe');
    expect(invocations[0]?.args.at(-1)).toBe(`${applicationPath}.exe`);
    expect(invocations[0]?.args.at(-2)).not.toContain(applicationPath);
  });

  test('recognizes Linux ELF applications but not executable scripts as applications', async () => {
    const elfDependencies = createDependencies('linux', {
      readPrefix: async () => Uint8Array.from([0x7f, 0x45, 0x4c, 0x46]),
    });
    const scriptDependencies = createDependencies('linux', {
      readPrefix: async () => new TextEncoder().encode('#!/b'),
    });
    const target = { absolutePath: '/opt/editor', kind: 'file' as const, mode: 0o100755 };

    await expect(describeTerminalApplication(target, elfDependencies)).resolves.toMatchObject({
      name: 'editor',
    });
    await expect(describeTerminalApplication(target, scriptDependencies)).resolves.toBeUndefined();
  });
});

function createDependencies(
  platform: NodeJS.Platform,
  overrides: Partial<TerminalApplicationIdentityDependencies<string>> = {},
): TerminalApplicationIdentityDependencies<string> {
  return {
    platform,
    locale: 'en-US',
    runCommand: async () => '',
    readText: async () => '',
    readPrefix: async () => new Uint8Array(),
    readIcon: async () => undefined,
    ...overrides,
  };
}
