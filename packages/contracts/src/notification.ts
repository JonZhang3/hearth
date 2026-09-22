import { z } from 'zod';
import { unicodeTextSchema } from './unicode-text.ts';

export const NotificationTimingSchema = z.enum(['never', 'when-unfocused', 'always']);
export type NotificationTiming = z.infer<typeof NotificationTimingSchema>;

export const NotificationSoundModeSchema = z.enum(['system', 'application']);
export type NotificationSoundMode = z.infer<typeof NotificationSoundModeSchema>;

export const NotificationAuthorizationSchema = z.enum([
  'authorized',
  'denied',
  'not-determined',
  'unknown',
]);
export type NotificationAuthorization = z.infer<typeof NotificationAuthorizationSchema>;

export const NotificationSettingSchema = z.enum([
  'enabled',
  'disabled',
  'not-supported',
  'unknown',
]);

export const NotificationPermissionStatusSchema = z.object({
  authorization: NotificationAuthorizationSchema,
  alert: NotificationSettingSchema,
  sound: NotificationSettingSchema,
  authoritative: z.boolean(),
});
export type NotificationPermissionStatus = z.infer<typeof NotificationPermissionStatusSchema>;

export const NotificationDispatchResultSchema = z.object({
  state: z.enum([
    'shown',
    'skipped-policy',
    'skipped-duplicate',
    'unsupported',
    'permission-blocked',
    'failed',
    'unknown',
  ]),
  error: z.string().max(512).optional(),
});
export type NotificationDispatchResult = z.infer<typeof NotificationDispatchResultSchema>;

export const NotificationNavigationTargetSchema = z.discriminatedUnion('kind', [
  z.object({
    kind: z.literal('terminal-pane'),
    workspaceId: z.string().min(1),
    tabId: z.string().min(1),
    paneId: z.string().min(1),
  }),
  z.object({
    kind: z.literal('chat-thread'),
    workspaceId: z.string().min(1),
    threadId: z.string().min(1),
  }),
]);
export type NotificationNavigationTarget = z.infer<typeof NotificationNavigationTargetSchema>;

/** Generic request accepted by Electron Main from trusted product features. */
export const SystemNotificationRequestSchema = z.object({
  id: z.string().min(1).max(256),
  category: z.string().min(1).max(64),
  title: unicodeTextSchema(128, 'Notification title'),
  body: unicodeTextSchema(512, 'Notification body'),
  timing: NotificationTimingSchema,
  soundMode: NotificationSoundModeSchema.optional(),
  target: NotificationNavigationTargetSchema.optional(),
});
export type SystemNotificationRequest = z.infer<typeof SystemNotificationRequestSchema>;
