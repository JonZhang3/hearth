import { describe, expect, test } from 'bun:test';

import {
  writeNativeFileClipboard,
  type NativeFileClipboardDependencies,
} from '../src/main/native-file-clipboard';

interface ClipboardCall {
  type: 'buffer' | 'command';
  formatOrCommand: string;
  argsOrValue: string[] | string;
  payload?: string;
}

/** Creates observable clipboard dependencies without invoking platform processes. */
function createDependencies(
  platform: NodeJS.Platform,
  commandFailures = 0,
  desktop?: string,
): { calls: ClipboardCall[]; dependencies: NativeFileClipboardDependencies } {
  const calls: ClipboardCall[] = [];
  let attempts = 0;
  return {
    calls,
    dependencies: {
      platform,
      desktop,
      toFileUrl: (absolutePath) => `file://${absolutePath}`,
      writeBuffer: (format, value) =>
        calls.push({
          type: 'buffer',
          formatOrCommand: format,
          argsOrValue: value.toString('utf8'),
        }),
      runCommand: async (command, args, payload) => {
        calls.push({ type: 'command', formatOrCommand: command, argsOrValue: args, payload });
        attempts += 1;
        if (attempts <= commandFailures) throw new Error('Unavailable');
      },
    },
  };
}

describe('native file clipboard', () => {
  test('writes the macOS file URL clipboard type', async () => {
    const fixture = createDependencies('darwin');
    await writeNativeFileClipboard('/workspace/file.txt', fixture.dependencies);
    expect(fixture.calls).toEqual([
      {
        type: 'buffer',
        formatOrCommand: 'public.file-url',
        argsOrValue: 'file:///workspace/file.txt',
      },
    ]);
  });

  test('writes a Windows file-drop list without interpreting the path as PowerShell source', async () => {
    const fixture = createDependencies('win32');
    await writeNativeFileClipboard("C:\\work\\it's.txt", fixture.dependencies);
    expect(fixture.calls[0]).toMatchObject({ type: 'command', formatOrCommand: 'powershell.exe' });
    const args = fixture.calls[0]?.argsOrValue as string[];
    expect(args).toContain('-Sta');
    expect(args).toContain('-EncodedCommand');
    const script = Buffer.from(args.at(-1) ?? '', 'base64').toString('utf16le');
    expect(script).toContain('System.Collections.Specialized.StringCollection');
    expect(script).toContain('Clipboard]::SetFileDropList');
    const encodedPath = script.match(/FromBase64String\('([^']+)'\)/)?.[1] ?? '';
    expect(Buffer.from(encodedPath, 'base64').toString('utf16le')).toBe("C:\\work\\it's.txt");
  });

  test('falls back from Wayland and X11 helpers to the GNOME clipboard type', async () => {
    const fixture = createDependencies('linux', 2, 'GNOME');
    await writeNativeFileClipboard('/workspace/folder', fixture.dependencies);
    expect(fixture.calls.map(({ formatOrCommand }) => formatOrCommand)).toEqual([
      'wl-copy',
      'xclip',
      'x-special/gnome-copied-files',
    ]);
    expect(fixture.calls[2]?.argsOrValue).toBe('copy\nfile:///workspace/folder\n');
  });

  test('uses the URI list convention on KDE desktops', async () => {
    const fixture = createDependencies('linux', 0, 'KDE');
    await writeNativeFileClipboard('/workspace/file.txt', fixture.dependencies);
    expect(fixture.calls[0]).toMatchObject({
      formatOrCommand: 'wl-copy',
      argsOrValue: ['--type', 'text/uri-list'],
      payload: 'file:///workspace/file.txt\r\n',
    });
  });
});
