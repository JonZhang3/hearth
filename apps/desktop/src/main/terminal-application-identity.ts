import { basename, extname, join } from 'node:path';

import type {
  TerminalApplicationIdentity,
  TerminalLinkTargetMetadata,
} from './terminal-link-access';

export interface TerminalApplicationIdentityDependencies<TIcon> {
  readonly platform: NodeJS.Platform;
  readonly locale: string;
  runCommand(command: string, args: readonly string[]): Promise<string>;
  readText(path: string): Promise<string>;
  readPrefix(path: string, bytes: number): Promise<Uint8Array>;
  readIcon(path: string): Promise<TIcon | undefined>;
}

const WINDOWS_APPLICATION_EXTENSIONS = new Set(['.com', '.exe', '.msi', '.msix']);

/** Reads a trustworthy platform display identity only when the target itself is an application. */
export async function describeTerminalApplication<TIcon>(
  target: TerminalLinkTargetMetadata,
  dependencies: TerminalApplicationIdentityDependencies<TIcon>,
): Promise<TerminalApplicationIdentity<TIcon> | undefined> {
  let name: string | undefined;
  if (dependencies.platform === 'darwin') {
    if (target.kind !== 'directory' || extname(target.absolutePath).toLowerCase() !== '.app')
      return undefined;
    name = await readMacApplicationName(target.absolutePath, dependencies);
  } else if (dependencies.platform === 'win32') {
    if (
      target.kind !== 'file' ||
      !WINDOWS_APPLICATION_EXTENSIONS.has(extname(target.absolutePath).toLowerCase())
    )
      return undefined;
    name = await readWindowsApplicationName(target.absolutePath, dependencies);
  } else if (dependencies.platform === 'linux') {
    name = await readLinuxApplicationName(target, dependencies);
    if (!name) return undefined;
  } else {
    return undefined;
  }

  const safeName = sanitizeApplicationName(name) ?? applicationFileName(target.absolutePath);
  const icon = await dependencies.readIcon(target.absolutePath).catch(() => undefined);
  return { name: safeName, ...(icon === undefined ? {} : { icon }) };
}

/** Parses a localized Linux Desktop Entry name without accepting values outside its main group. */
export function parseDesktopApplicationName(contents: string, locale: string): string | undefined {
  let inDesktopEntry = false;
  const values = new Map<string, string>();
  for (const rawLine of contents.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (line.startsWith('[') && line.endsWith(']')) {
      inDesktopEntry = line === '[Desktop Entry]';
      continue;
    }
    if (!inDesktopEntry || !line || line.startsWith('#')) continue;
    const separator = line.indexOf('=');
    if (separator > 0) values.set(line.slice(0, separator), line.slice(separator + 1));
  }
  if (values.get('Type') !== 'Application' || values.get('Hidden')?.toLowerCase() === 'true')
    return undefined;
  for (const key of desktopLocaleKeys(locale)) {
    const name = sanitizeApplicationName(values.get(key));
    if (name) return name;
  }
  return sanitizeApplicationName(values.get('Name'));
}

/** Removes control characters and bounds untrusted application metadata used in native dialogs. */
export function sanitizeApplicationName(value: string | undefined): string | undefined {
  const sanitized = value
    ?.replace(/[\u0000-\u001f\u007f\u200e\u200f\u202a-\u202e\u2066-\u2069]/gu, '')
    .trim()
    .slice(0, 128);
  return sanitized || undefined;
}

async function readMacApplicationName<TIcon>(
  bundlePath: string,
  dependencies: TerminalApplicationIdentityDependencies<TIcon>,
): Promise<string> {
  const metadataName = sanitizeApplicationName(
    await dependencies
      .runCommand('/usr/bin/mdls', ['-raw', '-name', 'kMDItemDisplayName', bundlePath])
      .catch(() => ''),
  );
  if (metadataName && metadataName !== '(null)') return metadataName.replace(/\.app$/i, '');

  const infoPlist = join(bundlePath, 'Contents', 'Info.plist');
  for (const key of ['CFBundleDisplayName', 'CFBundleName']) {
    const value = sanitizeApplicationName(
      await dependencies
        .runCommand('/usr/libexec/PlistBuddy', ['-c', `Print :${key}`, infoPlist])
        .catch(() => ''),
    );
    if (value) return value;
  }
  return applicationFileName(bundlePath);
}

async function readWindowsApplicationName<TIcon>(
  applicationPath: string,
  dependencies: TerminalApplicationIdentityDependencies<TIcon>,
): Promise<string> {
  const script = [
    '$item = Get-Item -LiteralPath $args[0]',
    '$description = $item.VersionInfo.FileDescription',
    'if (-not $description) { $description = $item.VersionInfo.ProductName }',
    'if ($description) { [Console]::Out.Write($description) }',
  ].join('; ');
  return (
    sanitizeApplicationName(
      await dependencies
        .runCommand('powershell.exe', [
          '-NoLogo',
          '-NoProfile',
          '-NonInteractive',
          '-Command',
          script,
          applicationPath,
        ])
        .catch(() => ''),
    ) ?? applicationFileName(applicationPath)
  );
}

async function readLinuxApplicationName<TIcon>(
  target: TerminalLinkTargetMetadata,
  dependencies: TerminalApplicationIdentityDependencies<TIcon>,
): Promise<string | undefined> {
  if (target.kind !== 'file') return undefined;
  const extension = extname(target.absolutePath).toLowerCase();
  if (extension === '.desktop') {
    const contents = await dependencies.readText(target.absolutePath).catch(() => '');
    return (
      parseDesktopApplicationName(contents, dependencies.locale) ??
      applicationFileName(target.absolutePath)
    );
  }
  if (extension === '.appimage') return applicationFileName(target.absolutePath);
  if ((target.mode & 0o111) === 0) return undefined;
  const prefix = await dependencies
    .readPrefix(target.absolutePath, 4)
    .catch(() => new Uint8Array());
  return prefix.length === 4 &&
    prefix[0] === 0x7f &&
    prefix[1] === 0x45 &&
    prefix[2] === 0x4c &&
    prefix[3] === 0x46
    ? applicationFileName(target.absolutePath)
    : undefined;
}

function desktopLocaleKeys(locale: string): string[] {
  const normalized = locale.replace('-', '_');
  const language = normalized.split('_')[0];
  return [...new Set([`Name[${normalized}]`, `Name[${language}]`])];
}

function applicationFileName(path: string): string {
  return basename(path, extname(path));
}
