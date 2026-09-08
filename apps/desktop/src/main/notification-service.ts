import { BrowserWindow, Notification } from 'electron';
import type { NotificationNavigationTarget, SystemNotificationRequest } from '@hearth/contracts';

const MAX_RECENT_NOTIFICATION_IDS = 512;

/** Owns native notification delivery policy independently of product-specific event parsing. */
export class NotificationService {
  private readonly recentIds = new Set<string>();

  constructor(private readonly onActivate: (target: NotificationNavigationTarget) => void) {}

  dispatch(request: SystemNotificationRequest): { shown: boolean } {
    if (
      request.timing === 'never'
      || (request.timing === 'when-unfocused' && BrowserWindow.getFocusedWindow() !== null)
      || this.recentIds.has(request.id)
      || !Notification.isSupported()
    ) return { shown: false };
    this.recentIds.add(request.id);
    while (this.recentIds.size > MAX_RECENT_NOTIFICATION_IDS) {
      const oldest = this.recentIds.values().next().value;
      if (oldest) this.recentIds.delete(oldest);
      else break;
    }
    try {
      const notification = new Notification({ title: request.title, body: request.body });
      if (request.target) notification.once('click', () => this.onActivate(request.target!));
      notification.show();
      return { shown: true };
    } catch {
      return { shown: false };
    }
  }
}
