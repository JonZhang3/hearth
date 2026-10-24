import { z } from 'zod';
import { WorkspaceIdSchema } from './workspace.ts';
import { BrowserAnnotationSchema, BrowserTabIdSchema } from './browser-annotation.ts';
export * from './browser-annotation.ts';

export const BrowserGuestRegistrationSchema = z.object({
  tabId: BrowserTabIdSchema,
  workspaceId: WorkspaceIdSchema,
  webContentsId: z.number().int().positive(),
  partition: z.string().min(1).max(256),
  zoom: z.number().min(0.25).max(5),
  colorScheme: z.enum(['system', 'light', 'dark']),
});
export type BrowserGuestRegistration = z.infer<typeof BrowserGuestRegistrationSchema>;

/** Physical viewport size whose rendered frame is needed before revealing a retained guest. */
export const BrowserFrameReadyInputSchema = z.object({
  tabId: BrowserTabIdSchema,
  webContentsId: z.number().int().positive(),
  width: z.number().int().positive().max(65_536),
  height: z.number().int().positive().max(65_536),
});
export type BrowserFrameReadyInput = z.infer<typeof BrowserFrameReadyInputSchema>;

export const BrowserGuestCommandSchema = z.discriminatedUnion('action', [
  z.object({
    tabId: BrowserTabIdSchema,
    action: z.literal('navigate'),
    url: z.string().min(1).max(16_384),
  }),
  z.object({
    tabId: BrowserTabIdSchema,
    action: z.enum(['back', 'forward', 'reload', 'hard-reload', 'stop', 'open-devtools']),
  }),
  z.object({
    tabId: BrowserTabIdSchema,
    action: z.literal('set-zoom'),
    zoom: z.number().min(0.25).max(5),
  }),
  z.object({
    tabId: BrowserTabIdSchema,
    action: z.literal('set-color-scheme'),
    colorScheme: z.enum(['system', 'light', 'dark']),
  }),
  z.object({ tabId: BrowserTabIdSchema, action: z.enum(['clear-cookies', 'clear-cache']) }),
]);
export type BrowserGuestCommand = z.infer<typeof BrowserGuestCommandSchema>;

export const BrowserCaptureArtifactSchema = z.object({
  path: z.string().min(1),
  dataUrl: z.string().min(1),
  createdAt: z.string().datetime(),
  clipboardCopied: z.boolean().default(false),
});
export type BrowserCaptureArtifact = z.infer<typeof BrowserCaptureArtifactSchema>;

export const BrowserCaptureOptionsSchema = z.object({
  persist: z.boolean().default(true),
  copyToClipboard: z.boolean().default(false),
});
export type BrowserCaptureOptions = z.infer<typeof BrowserCaptureOptionsSchema>;

export const BrowserPreviewFrameSchema = z.object({
  dataUrl: z.string().min(1),
  createdAt: z.string().datetime(),
});
export type BrowserPreviewFrame = z.infer<typeof BrowserPreviewFrameSchema>;

export const BrowserElementReferenceSchema = z.object({
  url: z.string().max(16_384),
  selector: z.string().min(1).max(4_096),
  tagName: z.string().min(1).max(128),
  text: z.string().max(2_000),
});
export type BrowserElementReference = z.infer<typeof BrowserElementReferenceSchema>;

export const BrowserAnnotationThemeSchema = z
  .record(
    z
      .string()
      .regex(/^--[A-Za-z0-9_-]+$/)
      .max(64),
    z.string().max(4096),
  )
  .refine((value) => Object.keys(value).length <= 128);

export const BrowserPickInputSchema = z.object({
  tabId: BrowserTabIdSchema,
  locale: z.enum(['en', 'zh-CN']),
  theme: BrowserAnnotationThemeSchema,
  initialAnnotation: BrowserAnnotationSchema.omit({ screenshot: true }).optional(),
});
export type BrowserPickInput = z.infer<typeof BrowserPickInputSchema>;

export const BrowserAnnotationResultSchema = z.object({
  annotation: BrowserAnnotationSchema,
  screenshotFailed: z.boolean().optional(),
});
export type BrowserAnnotationResult = z.infer<typeof BrowserAnnotationResultSchema>;

export const BrowserLocalServerSchema = z.object({
  host: z.string().min(1).max(253),
  port: z.number().int().min(1).max(65_535),
  url: z.string().url().max(2_048),
  processName: z.string().min(1).max(256).optional(),
  pid: z.number().int().positive(),
});
export type BrowserLocalServer = z.infer<typeof BrowserLocalServerSchema>;

/** Bounded keyboard policy published only by the trusted owner Renderer. */
const BrowserShortcutInputSchema = z.object({
  type: z.enum(['keyDown', 'keyUp']).optional(),
  key: z.string().min(1).max(32),
  code: z.string().max(64).optional(),
  altKey: z.boolean(),
  ctrlKey: z.boolean(),
  metaKey: z.boolean(),
  shiftKey: z.boolean(),
  repeat: z.boolean().optional(),
  isComposing: z.boolean().optional(),
});
export const BrowserShortcutPolicySchema = z.object({
  /** Enables only the bounded navigation/release events of an active Tab switcher. */
  tabSwitcherActive: z.boolean().optional(),
  recording: z.boolean(),
  bindings: z
    .array(
      z.object({
        id: z.string().min(1).max(80),
        guest: z.boolean(),
        chord: z
          .array(
            z.object({
              key: z.string().min(1).max(32),
              modifiers: z.array(z.enum(['ctrl', 'alt', 'shift', 'meta'])).max(4),
            }),
          )
          .length(1),
      }),
    )
    .max(100),
});
export type BrowserShortcutPolicy = z.infer<typeof BrowserShortcutPolicySchema>;
export const BrowserShortcutEventSchema = z.object({
  tabId: BrowserTabIdSchema,
  webContentsId: z.number().int().positive(),
  input: BrowserShortcutInputSchema,
});
export type BrowserShortcutEvent = z.infer<typeof BrowserShortcutEventSchema>;
