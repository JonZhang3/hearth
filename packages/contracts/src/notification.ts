import { z } from 'zod';

export const NotificationTimingSchema = z.enum(['never', 'when-unfocused', 'always']);
export type NotificationTiming = z.infer<typeof NotificationTimingSchema>;

export const NotificationNavigationTargetSchema = z.object({
  kind: z.literal('terminal-pane'),
  workspaceId: z.string().min(1),
  tabId: z.string().min(1),
  paneId: z.string().min(1),
});
export type NotificationNavigationTarget = z.infer<typeof NotificationNavigationTargetSchema>;

/** Generic request accepted by Electron Main from trusted product features. */
export const SystemNotificationRequestSchema = z.object({
  id: z.string().min(1).max(256),
  category: z.string().min(1).max(64),
  title: z.string().min(1).max(128),
  body: z.string().min(1).max(512),
  timing: NotificationTimingSchema,
  target: NotificationNavigationTargetSchema.optional(),
});
export type SystemNotificationRequest = z.infer<typeof SystemNotificationRequestSchema>;
