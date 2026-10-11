import { accessSync, constants } from 'node:fs';
import { writeFile } from 'node:fs/promises';
import { delimiter, join } from 'node:path';
import { HearthRuntimeError } from './errors.ts';

const POSIX_HELPER = String.raw`#!/bin/sh
exec "$HEARTH_ASKPASS_SHELL" "$HEARTH_ASKPASS_HELPER" "$@"
`;
const BASH_HELPER = String.raw`exec 3<>/dev/tcp/127.0.0.1/"$HEARTH_ASKPASS_PORT" || exit 1
printf '%s\n%s\n%s\0' "$HEARTH_ASKPASS_TOKEN" "$SSH_ASKPASS_PROMPT" "$1" >&3
IFS= read -r -t 180 status <&3 || exit 1
[ "$status" = ok ] || exit 1
cat <&3
`;
const WINDOWS_HELPER = String.raw`$ErrorActionPreference = 'Stop'
$client = New-Object System.Net.Sockets.TcpClient
try {
  $client.Connect('127.0.0.1', [int]$env:HEARTH_ASKPASS_PORT)
  $stream = $client.GetStream()
  $stream.ReadTimeout = 180000
  $stream.WriteTimeout = 5000
  $encoding = New-Object System.Text.UTF8Encoding($false)
  $request = $encoding.GetBytes($env:HEARTH_ASKPASS_TOKEN + [char]10 + $env:SSH_ASKPASS_PROMPT + [char]10 + $args[0] + [char]0)
  $stream.Write($request, 0, $request.Length)
  $reader = New-Object System.IO.StreamReader($stream, $encoding)
  if ($reader.ReadLine() -ne 'ok') { exit 1 }
  [Console]::OutputEncoding = $encoding
  [Console]::Out.Write($reader.ReadToEnd())
} catch { exit 1 } finally { $client.Dispose() }
`;

/** Uses system shells so askpass works with Electron's RunAsNode fuse disabled, without writing credentials to disk. */
export async function createSshAskpass(directory: string): Promise<{
  wrapper: string;
  env: { HEARTH_ASKPASS_SHELL: string; HEARTH_ASKPASS_HELPER: string };
}> {
  const windows = process.platform === 'win32';
  const helperPath = join(directory, windows ? 'helper.ps1' : 'helper.sh');
  const wrapper = join(directory, windows ? 'askpass.cmd' : 'askpass');
  let shell = '';
  if (!windows) {
    shell =
      [
        '/bin/bash',
        '/usr/bin/bash',
        ...(process.env.PATH ?? '')
          .split(delimiter)
          .filter(Boolean)
          .map((entry) => join(entry, 'bash')),
      ].find((candidate) => {
        try {
          accessSync(candidate, constants.X_OK);
          return true;
        } catch {
          return false;
        }
      }) ?? '';
    if (!shell)
      throw new HearthRuntimeError(
        'SSH_CLIENT_UNAVAILABLE',
        'Bash is required for OpenSSH authentication.',
      );
  }
  await writeFile(helperPath, windows ? WINDOWS_HELPER : BASH_HELPER, { mode: 0o600 });
  await writeFile(
    wrapper,
    windows
      ? '@echo off\r\n"%SystemRoot%\\System32\\WindowsPowerShell\\v1.0\\powershell.exe" -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "%HEARTH_ASKPASS_HELPER%" %*\r\n'
      : POSIX_HELPER,
    { mode: 0o700 },
  );
  return { wrapper, env: { HEARTH_ASKPASS_SHELL: shell, HEARTH_ASKPASS_HELPER: helperPath } };
}
