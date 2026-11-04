import { execFile } from 'node:child_process';
import { dirname, join } from 'node:path';
import { app, BrowserWindow, Notification, shell } from 'electron';
import { windowsAppIdentity } from './windows-app-identity';
import { getWindowsNotificationPermission } from './windows-notification-permission';
import {
  NotificationPermissionStatusSchema,
  type NotificationDispatchResult,
  type NotificationNavigationTarget,
  type NotificationPermissionStatus,
  type SystemNotificationRequest,
} from '@hearth/contracts';

const MAX_RECENT_NOTIFICATION_IDS = 512;
const DISPLAY_CONFIRMATION_TIMEOUT_MS = 2_500;
const REFERENCE_RELEASE_TIMEOUT_MS = 5 * 60_000;
const HELPER_STATUS_TIMEOUT_MS = 6_000;
const HELPER_REQUEST_TIMEOUT_MS = 305_000;
const MACOS_BUNDLE_ID = 'dev.ifhearth';
const UNKNOWN_PERMISSION: NotificationPermissionStatus = {
  authorization: 'unknown',
  alert: 'unknown',
  sound: 'unknown',
  authoritative: false,
};

/** Owns native notification permission, delivery policy, lifetime, and activation. */
export class NotificationService {
  private readonly recentIds = new Set<string>();
  private readonly active = new Map<string, Notification>();
  private readonly inFlight = new Set<string>();
  private permissionRequest?: Promise<NotificationPermissionStatus>;
  private windowsPermissionQuery?: Promise<NotificationPermissionStatus>;

  constructor(
    private readonly onActivate: (target: NotificationNavigationTarget) => void,
    private readonly resolveApplicationIcon?: () => string,
  ) {}

  /** Reads native permission without treating an unavailable query as permission granted. */
  getPermissionStatus(): Promise<NotificationPermissionStatus> {
    if (process.platform === 'win32') {
      // Electron initializes the toast presenter (including Windows identity registration)
      // lazily. Do this before asking WinRT about the identity, without showing a toast.
      if (!Notification.isSupported()) return Promise.resolve(UNKNOWN_PERMISSION);
      this.windowsPermissionQuery ??= getWindowsNotificationPermission(
        windowsAppIdentity(app.isPackaged).appId,
      ).finally(() => {
        this.windowsPermissionQuery = undefined;
      });
      return this.windowsPermissionQuery;
    }
    return process.platform === 'darwin'
      ? this.runPermissionHelper('status')
      : Promise.resolve(UNKNOWN_PERMISSION);
  }

  /** Coalesces concurrent permission requests and lets macOS suppress repeated denied prompts. */
  requestPermission(): Promise<NotificationPermissionStatus> {
    if (process.platform === 'win32') return this.getPermissionStatus();
    if (process.platform !== 'darwin') return Promise.resolve(UNKNOWN_PERMISSION);
    if (this.permissionRequest) return this.permissionRequest;
    this.permissionRequest = this.runPermissionHelper('request').finally(() => {
      this.permissionRequest = undefined;
    });
    return this.permissionRequest;
  }

  /** Requests permission on first launch only when the system has not recorded a decision. */
  async requestInitialPermission(): Promise<void> {
    const current = await this.getPermissionStatus();
    if (current.authorization === 'not-determined') await this.requestPermission();
  }

  /** Opens the platform notification settings without weakening application security. */
  async openSystemSettings(): Promise<void> {
    if (process.platform === 'darwin')
      await shell.openExternal(
        `x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=${encodeURIComponent(MACOS_BUNDLE_ID)}`,
      );
    else if (process.platform === 'win32') await shell.openExternal('ms-settings:notifications');
  }

  /** Sends a native notification and reports the actual Electron delivery callback. */
  async dispatch(request: SystemNotificationRequest): Promise<NotificationDispatchResult> {
    if (this.isPolicyBlocked(request)) return { state: 'skipped-policy' };
    if (this.recentIds.has(request.id) || this.inFlight.has(request.id))
      return { state: 'skipped-duplicate' };
    if (!Notification.isSupported()) return { state: 'unsupported' };
    // Reserve the identity before permission IPC yields so concurrent copies cannot both show.
    this.inFlight.add(request.id);
    try {
      if (process.platform === 'darwin') {
        let permission = await this.getPermissionStatus();
        if (permission.authorization === 'not-determined')
          permission = await this.requestPermission();
        if (permission.authorization === 'denied' || permission.alert === 'disabled')
          return { state: 'permission-blocked' };
        if (this.isPolicyBlocked(request)) return { state: 'skipped-policy' };
      }
      return await this.show(request);
    } finally {
      this.inFlight.delete(request.id);
    }
  }

  private show(request: SystemNotificationRequest): Promise<NotificationDispatchResult> {
    return new Promise((resolve) => {
      // macOS owns the leading application icon. Passing `icon` adds a separate
      // image on the right side of the notification banner.
      const icon = process.platform === 'darwin' ? undefined : this.resolveApplicationIcon?.();
      const usesApplicationSound = request.soundMode === 'application';
      const notification = new Notification({
        id: request.id,
        groupId: request.category,
        title: request.title,
        body: request.body,
        ...(usesApplicationSound ? { silent: true } : {}),
        ...(process.platform === 'darwin' && !usesApplicationSound ? { sound: 'default' } : {}),
        ...(icon ? { icon } : {}),
      });
      let settled = false;
      let releaseTimer: ReturnType<typeof setTimeout> | undefined;
      const release = () => {
        if (releaseTimer) clearTimeout(releaseTimer);
        this.active.delete(request.id);
      };
      const settle = (result: NotificationDispatchResult) => {
        if (settled) return;
        settled = true;
        clearTimeout(confirmationTimer);
        if (result.state === 'shown') {
          this.remember(request.id);
          releaseTimer = setTimeout(release, REFERENCE_RELEASE_TIMEOUT_MS);
          releaseTimer.unref?.();
        } else release();
        resolve(result);
      };
      const confirmationTimer = setTimeout(
        () => settle({ state: 'unknown' }),
        DISPLAY_CONFIRMATION_TIMEOUT_MS,
      );
      notification.once('show', () => settle({ state: 'shown' }));
      notification.once('failed', (_event, error) => {
        const message = typeof error === 'string' ? error : 'Native notification failed.';
        console.warn(`[notifications] ${request.id} failed: ${message}`);
        settle({ state: 'failed', error: message.slice(0, 512) });
      });
      notification.once('close', release);
      if (request.target) notification.once('click', () => this.onActivate(request.target!));
      this.active.set(request.id, notification);
      try {
        notification.show();
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        console.warn(`[notifications] ${request.id} failed: ${message}`);
        settle({ state: 'failed', error: message.slice(0, 512) });
      }
    });
  }

  private remember(id: string): void {
    this.recentIds.add(id);
    while (this.recentIds.size > MAX_RECENT_NOTIFICATION_IDS) {
      const oldest = this.recentIds.values().next().value;
      if (oldest) this.recentIds.delete(oldest);
      else break;
    }
  }

  private isPolicyBlocked(request: SystemNotificationRequest): boolean {
    return (
      request.timing === 'never' ||
      (request.timing === 'when-unfocused' && BrowserWindow.getFocusedWindow() !== null)
    );
  }

  private runPermissionHelper(
    operation: 'status' | 'request',
  ): Promise<NotificationPermissionStatus> {
    const helper = join(dirname(process.execPath), 'hearth-notification-permission');
    // Let the native request wait for user input while keeping a slightly longer
    // Node watchdog than the helper's own timeout.
    const timeout = operation === 'request' ? HELPER_REQUEST_TIMEOUT_MS : HELPER_STATUS_TIMEOUT_MS;
    return new Promise((resolve) => {
      execFile(helper, [operation], { timeout }, (error, stdout) => {
        if (error) {
          console.warn(`[notifications] permission ${operation} failed: ${error.message}`);
          resolve(UNKNOWN_PERMISSION);
          return;
        }
        try {
          const parsed = NotificationPermissionStatusSchema.safeParse({
            ...JSON.parse(stdout.trim()),
            authoritative: true,
          });
          resolve(parsed.success ? parsed.data : UNKNOWN_PERMISSION);
        } catch {
          resolve(UNKNOWN_PERMISSION);
        }
      });
    });
  }
}
