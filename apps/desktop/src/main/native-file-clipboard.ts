export interface NativeFileClipboardDependencies {
  platform: NodeJS.Platform;
  desktop?: string;
  toFileUrl(absolutePath: string): string;
  writeBuffer(format: string, value: Buffer): void;
  runCommand(command: string, args: string[], payload?: string): Promise<void>;
}

/** Encodes PowerShell source using the UTF-16LE representation required by EncodedCommand. */
function encodePowerShellCommand(source: string): string {
  return Buffer.from(source, 'utf16le').toString('base64');
}

/** Writes one filesystem entry using the clipboard convention expected by each desktop platform. */
export async function writeNativeFileClipboard(
  absolutePath: string,
  dependencies: NativeFileClipboardDependencies,
): Promise<void> {
  const fileUrl = dependencies.toFileUrl(absolutePath);
  if (dependencies.platform === 'darwin') {
    dependencies.writeBuffer('public.file-url', Buffer.from(fileUrl, 'utf8'));
    return;
  }
  if (dependencies.platform === 'win32') {
    const encodedPath = Buffer.from(absolutePath, 'utf16le').toString('base64');
    const script = [
      'Add-Type -AssemblyName System.Windows.Forms',
      `$path = [System.Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('${encodedPath}'))`,
      '$paths = [System.Collections.Specialized.StringCollection]::new()',
      '[void]$paths.Add($path)',
      '[System.Windows.Forms.Clipboard]::SetFileDropList($paths)',
    ].join('; ');
    await dependencies.runCommand('powershell.exe', [
      '-NoProfile',
      '-NonInteractive',
      '-Sta',
      '-EncodedCommand',
      encodePowerShellCommand(script),
    ]);
    return;
  }

  const kdeDesktop = dependencies.desktop?.toLowerCase().includes('kde') ?? false;
  const mimeType = kdeDesktop ? 'text/uri-list' : 'x-special/gnome-copied-files';
  const payload = kdeDesktop ? `${fileUrl}\r\n` : `copy\n${fileUrl}\n`;
  try {
    await dependencies.runCommand('wl-copy', ['--type', mimeType], payload);
  } catch {
    try {
      await dependencies.runCommand(
        'xclip',
        ['-selection', 'clipboard', '-target', mimeType, '-in'],
        payload,
      );
    } catch {
      dependencies.writeBuffer(mimeType, Buffer.from(payload, 'utf8'));
    }
  }
}
