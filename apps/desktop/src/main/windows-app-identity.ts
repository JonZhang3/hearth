import { execFile } from 'node:child_process';
import { existsSync, unlinkSync, watch } from 'node:fs';
import { join, win32 } from 'node:path';
import { promisify } from 'node:util';
import type { ShortcutDetails } from 'electron';

export function windowsAppIdentity(packaged: boolean) {
  return packaged
    ? { appId: 'dev.ifhearth' as const, name: 'Hearth' }
    : { appId: 'dev.ifhearth.dev' as const, name: 'Hearth Dev' };
}
export type WindowsAppId = ReturnType<typeof windowsAppIdentity>['appId'];

/** Only migrate the auto-created Electron link belonging to this exact checkout. */
export function isLegacyDevelopmentShortcut(link: ShortcutDetails, executable: string): boolean {
  return (
    win32.normalize(link.target).toLowerCase() === win32.normalize(executable).toLowerCase() &&
    ['dev.ifhearth', 'dev.ifhearth.dev'].includes(link.appUserModelId ?? '') &&
    !link.args
  );
}

export function isOwnedDevelopmentShortcut(
  link: ShortcutDetails,
  executable: string,
  appPath: string,
): boolean {
  return (
    win32.normalize(link.target).toLowerCase() === win32.normalize(executable).toLowerCase() &&
    link.appUserModelId === windowsAppIdentity(false).appId &&
    /^"[^"]+"$/.test(link.args ?? '') &&
    win32.normalize(link.args!.slice(1, -1)).toLowerCase() ===
      win32.normalize(appPath).toLowerCase()
  );
}

type ShortcutShell = Pick<typeof import('electron').shell, 'readShortcutLink'>;

/** Electron's native toast registration can create its link asynchronously, after a query finishes. */
export function watchDevelopmentShortcuts(
  programs: string,
  executable: string,
  appPath: string,
  shell: ShortcutShell,
) {
  if (!existsSync(programs)) return () => {};
  let timer: ReturnType<typeof setTimeout> | undefined;
  const watcher = watch(programs, { persistent: false }, (_event, name) => {
    if (!name || !['electron.lnk', 'hearth dev.lnk'].includes(name.toString().toLowerCase()))
      return;
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => removeDevelopmentShortcuts(programs, executable, appPath, shell), 200);
    timer.unref();
  });
  watcher.on('error', (error) =>
    console.warn('[windows] Development shortcut watcher failed:', error),
  );
  return () => {
    if (timer) clearTimeout(timer);
    watcher.close();
  };
}

export function removeDevelopmentShortcuts(
  programs: string,
  executable: string,
  appPath: string,
  shell: ShortcutShell,
) {
  for (const name of ['Electron.lnk', 'Hearth Dev.lnk']) {
    const shortcut = join(programs, name);
    if (!existsSync(shortcut)) continue;
    try {
      const link = shell.readShortcutLink(shortcut);
      const owned =
        name === 'Electron.lnk'
          ? isLegacyDevelopmentShortcut(link, executable)
          : isOwnedDevelopmentShortcut(link, executable, appPath);
      if (owned) unlinkSync(shortcut);
    } catch (error) {
      console.warn('[windows] Could not inspect or remove the development shortcut:', error);
    }
  }
}

/** Register app metadata without changing any notification permission switches. */
export async function prepareWindowsAppIdentity(
  options: {
    packaged: boolean;
    executable: string;
    appPath: string;
    appData: string;
    icon: string;
  },
  shell: ShortcutShell,
) {
  const identity = windowsAppIdentity(options.packaged);
  const reg = join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'reg.exe');
  const key = `HKCU\\Software\\Classes\\AppUserModelId\\${identity.appId}`;
  for (const [name, value] of [
    ['DisplayName', identity.name],
    ['IconUri', options.icon],
  ]) {
    await promisify(execFile)(reg, ['add', key, '/v', name, '/t', 'REG_SZ', '/d', value, '/f'], {
      windowsHide: true,
      timeout: 6000,
    });
  }
  if (options.packaged) return;
  const programs = join(options.appData, 'Microsoft', 'Windows', 'Start Menu', 'Programs');
  removeDevelopmentShortcuts(programs, options.executable, options.appPath, shell);
}
