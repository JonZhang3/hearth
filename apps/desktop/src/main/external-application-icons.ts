import { join, posix } from 'node:path';

const ICON_MAX_DATA_URL_LENGTH = 131_072;

export interface MacApplicationIconDependencies {
  makeTemporaryDirectory(): Promise<string>;
  readFile(path: string): Promise<Uint8Array>;
  removeTemporaryDirectory(path: string): Promise<void>;
  runCommand(command: string, args: readonly string[]): Promise<string>;
}

/** Reads the icon declared by a macOS application bundle and converts it to a bounded PNG data URL. */
export async function readMacApplicationIconDataUrl(
  bundlePath: string,
  dependencies: MacApplicationIconDependencies,
): Promise<string | null> {
  let temporaryDirectory: string | undefined;
  try {
    const infoPlistPath = join(bundlePath, 'Contents', 'Info.plist');
    const iconValue = (
      await dependencies.runCommand('/usr/libexec/PlistBuddy', [
        '-c',
        'Print :CFBundleIconFile',
        infoPlistPath,
      ])
    ).trim();
    const iconPath = resolveBundleIconPath(bundlePath, iconValue);
    if (!iconPath) return null;

    temporaryDirectory = await dependencies.makeTemporaryDirectory();
    const outputPath = join(temporaryDirectory, 'icon.png');
    await dependencies.runCommand('/usr/bin/sips', [
      '--resampleHeightWidthMax',
      '64',
      '-s',
      'format',
      'png',
      iconPath,
      '--out',
      outputPath,
    ]);
    const bytes = await dependencies.readFile(outputPath);
    if (bytes.length === 0) return null;
    const dataUrl = `data:image/png;base64,${Buffer.from(bytes).toString('base64')}`;
    return dataUrl.length <= ICON_MAX_DATA_URL_LENGTH ? dataUrl : null;
  } catch {
    return null;
  } finally {
    if (temporaryDirectory)
      await dependencies.removeTemporaryDirectory(temporaryDirectory).catch(() => undefined);
  }
}

/** Resolves only icon resources contained by the declared application bundle. */
export function resolveBundleIconPath(bundlePath: string, iconValue: string): string | null {
  const trimmed = iconValue.trim();
  if (!trimmed || posix.isAbsolute(trimmed)) return null;
  const iconFile = posix.extname(trimmed) ? trimmed : `${trimmed}.icns`;
  const resourcesPath = posix.resolve(bundlePath, 'Contents', 'Resources');
  const iconPath = posix.resolve(resourcesPath, iconFile);
  const relativePath = posix.relative(resourcesPath, iconPath);
  return relativePath && relativePath !== '..' && !relativePath.startsWith('../') ? iconPath : null;
}
