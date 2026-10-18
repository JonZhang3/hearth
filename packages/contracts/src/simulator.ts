import { z } from 'zod';
import { ThreadIdSchema } from './provider.ts';

export const SimulatorPlatformSchema = z.enum(['ios', 'android']);
export const SimulatorCapabilitySchema = z.enum([
  'screenshot',
  'video',
  'nativeSurface',
  'touch',
  'multiTouch',
  'text',
  'home',
  'back',
  'recents',
  'lock',
  'volume',
  'rotate',
  'record',
  'inspect',
  'logs',
  'debug',
  'airplane',
]);
export const SimulatorDeviceSchema = z.object({
  id: z.string().min(1).max(512),
  platform: SimulatorPlatformSchema,
  nativeId: z.string().min(1).max(256),
  transportId: z.string().max(256).optional(),
  name: z.string().max(512),
  screenCornerRadiusRatio: z.number().min(0).max(0.5).optional(),
  hardwareProfileId: z.string().max(512).optional(),
  deviceFamily: z.enum(['phone', 'tablet']).optional(),
  longPressButtons: z.array(z.enum(['home', 'lock', 'volumeUp', 'volumeDown'])).optional(),
  osVersion: z.string().max(128),
  state: z.enum(['stopped', 'booting', 'running', 'unavailable']),
  reason: z.string().max(2048).optional(),
  capabilities: z.array(SimulatorCapabilitySchema),
  screenMillimeters: z
    .object({ width: z.number().positive(), height: z.number().positive() })
    .optional(),
});
export const SimulatorEnvironmentSchema = z.object({
  platform: SimulatorPlatformSchema,
  available: z.boolean(),
  issues: z.array(z.string().max(2048)),
  toolchain: z.string().max(2048).optional(),
});
export const SimulatorPreferencesSchema = z.object({
  open: z.boolean().default(false),
  width: z.number().min(320).max(1200).default(380),
  selectedDeviceId: z.string().max(512).nullable().default(null),
  zoom: z
    .union([z.literal('fit'), z.literal('physical'), z.number().min(0.25).max(2)])
    .default('fit'),
  frame: z.boolean().default(true),
  backend: z.enum(['auto', 'h264']).default('auto'),
});
export const SimulatorAttachmentSchema = z.object({
  id: z.string().uuid(),
  threadId: ThreadIdSchema,
  deviceId: z.string().min(1).max(512),
  generation: z.number().int().nonnegative(),
  state: z.enum(['attached', 'reconnectable']),
});
export const SimulatorSnapshotSchema = z.object({
  devices: z.array(SimulatorDeviceSchema),
  environments: z.array(SimulatorEnvironmentSchema),
  attachments: z.array(SimulatorAttachmentSchema).max(4),
  claims: z.array(z.object({ deviceId: z.string(), threadId: ThreadIdSchema })),
  preferences: SimulatorPreferencesSchema,
});
export const SimulatorContextSchema = z.object({ threadId: ThreadIdSchema }).strict();
export const SimulatorTargetSchema = SimulatorContextSchema.extend({
  deviceId: z.string().min(1).max(512),
  generation: z.number().int().nonnegative(),
}).strict();
export const SimulatorAttachSchema = SimulatorContextSchema.extend({
  deviceId: z.string().min(1).max(512),
  boot: z.boolean().default(false),
}).strict();
export const SimulatorStreamRequestSchema = z
  .object({ target: SimulatorTargetSchema, token: z.string().uuid() })
  .strict();
export const SimulatorPreferencesInputSchema = SimulatorContextSchema.extend({
  patch: SimulatorPreferencesSchema.partial(),
}).strict();
export const SimulatorActionSchema = z.discriminatedUnion('kind', [
  z
    .object({
      kind: z.literal('button'),
      button: z.enum(['home', 'back', 'recents', 'lock', 'volumeUp', 'volumeDown']),
      press: z.enum(['short', 'long']).optional(),
    })
    .strict(),
  z.object({ kind: z.literal('text'), text: z.string().max(4096) }).strict(),
  z
    .object({
      kind: z.literal('key'),
      key: z.enum([
        'Enter',
        'Backspace',
        'Tab',
        'Escape',
        'ArrowUp',
        'ArrowDown',
        'ArrowLeft',
        'ArrowRight',
      ]),
    })
    .strict(),
  z.object({ kind: z.literal('rotate') }).strict(),
  z.object({ kind: z.literal('release') }).strict(),
  z
    .object({
      kind: z.literal('touch'),
      phase: z.enum(['down', 'move', 'up']),
      x: z.number().finite().nonnegative(),
      y: z.number().finite().nonnegative(),
      width: z.number().int().positive().max(16384),
      height: z.number().int().positive().max(16384),
    })
    .strict(),
]);
export const SimulatorInputSchema = SimulatorTargetSchema.extend({
  action: SimulatorActionSchema,
}).strict();
/** Preview pixels are not a substitute for the device's input coordinate space. */
export const SimulatorImageSchema = z.object({
  mimeType: z.literal('image/png'),
  base64: z.string().max(48 * 1024 * 1024),
  width: z.number().int().positive().max(16384),
  height: z.number().int().positive().max(16384),
  coordinateSpace: z.literal('screenshot_pixels'),
  generation: z.number().int().nonnegative(),
});
export type SimulatorDevice = z.infer<typeof SimulatorDeviceSchema>;
export type SimulatorEnvironment = z.infer<typeof SimulatorEnvironmentSchema>;
export type SimulatorAttachment = z.infer<typeof SimulatorAttachmentSchema>;
export type SimulatorPreferences = z.infer<typeof SimulatorPreferencesSchema>;
export type SimulatorSnapshot = z.infer<typeof SimulatorSnapshotSchema>;
export type SimulatorTarget = z.infer<typeof SimulatorTargetSchema>;
export type SimulatorAction = z.infer<typeof SimulatorActionSchema>;
export type SimulatorImage = z.infer<typeof SimulatorImageSchema>;
export type SimulatorCapability = z.infer<typeof SimulatorCapabilitySchema>;

export const SimulatorChangedEventSchema = z.object({
  type: z.literal('simulator.changed'),
  threadId: ThreadIdSchema,
});
