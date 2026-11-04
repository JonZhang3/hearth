import { execFile } from 'node:child_process';
import { join } from 'node:path';
import type { NotificationPermissionStatus } from '@hearth/contracts';
import type { WindowsAppId } from './windows-app-identity';

const UNKNOWN: NotificationPermissionStatus = {
  authorization: 'unknown',
  alert: 'unknown',
  sound: 'unknown',
  authoritative: false,
};

/** Reads WinRT settings, priming first-use Win32 identity like Microsoft's Toolkit. */
function readNativeSetting(appId: WindowsAppId): Promise<string> {
  const script = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
try {
  [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
  $notifier = [Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('${appId}')
  try {
    $setting = $notifier.get_Setting()
  } catch {
    if ($_.Exception.GetBaseException().HResult -ne -2147023728) { throw }
    # Non-MSIX apps need a first toast before Setting is available (0x80070490).
    # Suppress the banner and audio, expire quickly, and remove only our unique probe.
    [Windows.Data.Xml.Dom.XmlDocument, Windows.Data.Xml.Dom.XmlDocument, ContentType = WindowsRuntime] > $null
    [Windows.UI.Notifications.ToastNotification, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null
    $xml = New-Object Windows.Data.Xml.Dom.XmlDocument
    $xml.LoadXml('<toast><visual><binding template="ToastGeneric"><text>Hearth</text></binding></visual><audio silent="true"/></toast>')
    $toast = [Windows.UI.Notifications.ToastNotification]::new($xml)
    $toast.SuppressPopup = $true
    $toast.Tag = [Guid]::NewGuid().ToString('N')
    $toast.Group = 'permission-check'
    $toast.ExpirationTime = [DateTimeOffset]::Now.AddSeconds(15)
    try {
      $notifier.Show($toast)
    } finally {
      [Windows.UI.Notifications.ToastNotificationManager]::History.Remove($toast.Tag, $toast.Group, '${appId}')
    }
    $setting = $notifier.get_Setting()
  }
  [Console]::Out.Write($setting.ToString())
} catch {
  [Console]::Error.Write($_.Exception.Message)
  exit 1
}
`;
  return new Promise((resolve, reject) => {
    execFile(
      join(
        process.env.SystemRoot || 'C:\\Windows',
        'System32',
        'WindowsPowerShell',
        'v1.0',
        'powershell.exe',
      ),
      [
        '-NoLogo',
        '-NoProfile',
        '-NonInteractive',
        '-EncodedCommand',
        Buffer.from(script, 'utf16le').toString('base64'),
      ],
      { windowsHide: true, timeout: 6_000, maxBuffer: 16_384, encoding: 'utf8' },
      (error, stdout, stderr) =>
        error
          ? reject(
              new Error(
                stderr.trim().slice(0, 512) || `Native query failed (${error.code ?? 'unknown'}).`,
              ),
            )
          : resolve(stdout),
    );
  });
}

/** Keep failed/unknown responses distinct from both permission granted and denied. */
export async function getWindowsNotificationPermission(
  appId: WindowsAppId,
  readSetting: () => Promise<string> = () => readNativeSetting(appId),
): Promise<NotificationPermissionStatus> {
  try {
    const setting = (await readSetting()).trim();
    if (setting === 'Enabled') {
      return {
        authorization: 'authorized',
        alert: 'enabled',
        sound: 'unknown',
        authoritative: true,
      };
    }
    if (
      [
        'DisabledForApplication',
        'DisabledForUser',
        'DisabledByGroupPolicy',
        'DisabledByManifest',
      ].includes(setting)
    ) {
      return { authorization: 'denied', alert: 'disabled', sound: 'unknown', authoritative: true };
    }
  } catch (error) {
    console.warn(
      '[notifications] Windows permission query failed:',
      error instanceof Error ? error.message : String(error),
    );
  }
  return { ...UNKNOWN };
}
