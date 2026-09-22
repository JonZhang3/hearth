import { describe, expect, test } from 'bun:test';
import {
  readMacApplicationIconDataUrl,
  resolveBundleIconPath,
} from '../src/main/external-application-icons';

describe('external application icons', () => {
  test('resolves only icon files contained by a macOS application bundle', () => {
    expect(resolveBundleIconPath('/Applications/Zed.app', 'Zed')).toBe(
      '/Applications/Zed.app/Contents/Resources/Zed.icns',
    );
    expect(resolveBundleIconPath('/Applications/Zed.app', '../outside.icns')).toBeNull();
    expect(resolveBundleIconPath('/Applications/Zed.app', '/tmp/outside.icns')).toBeNull();
  });

  test('converts the declared bundle icon to a bounded PNG data URL', async () => {
    const commands: Array<{ command: string; args: readonly string[] }> = [];
    const removed: string[] = [];
    const dataUrl = await readMacApplicationIconDataUrl('/Applications/Zed.app', {
      makeTemporaryDirectory: async () => '/tmp/application-icon',
      readFile: async () => new Uint8Array([1, 2, 3]),
      removeTemporaryDirectory: async (directory) => {
        removed.push(directory);
      },
      runCommand: async (command, args) => {
        commands.push({ command, args });
        return command.endsWith('PlistBuddy') ? 'Zed.icns\n' : '';
      },
    });

    expect(dataUrl).toBe('data:image/png;base64,AQID');
    expect(commands).toEqual([
      {
        command: '/usr/libexec/PlistBuddy',
        args: ['-c', 'Print :CFBundleIconFile', '/Applications/Zed.app/Contents/Info.plist'],
      },
      {
        command: '/usr/bin/sips',
        args: [
          '--resampleHeightWidthMax',
          '64',
          '-s',
          'format',
          'png',
          '/Applications/Zed.app/Contents/Resources/Zed.icns',
          '--out',
          '/tmp/application-icon/icon.png',
        ],
      },
    ]);
    expect(removed).toEqual(['/tmp/application-icon']);
  });

  test('returns no icon and still removes temporary output after conversion failure', async () => {
    const removed: string[] = [];
    const dataUrl = await readMacApplicationIconDataUrl('/Applications/Zed.app', {
      makeTemporaryDirectory: async () => '/tmp/application-icon',
      readFile: async () => new Uint8Array(),
      removeTemporaryDirectory: async (directory) => {
        removed.push(directory);
      },
      runCommand: async (command) => {
        if (command.endsWith('PlistBuddy')) return 'Zed.icns';
        throw new Error('conversion failed');
      },
    });

    expect(dataUrl).toBeNull();
    expect(removed).toEqual(['/tmp/application-icon']);
  });
});
