import { z } from 'zod';
import { WorkspaceIdSchema } from './workspace.ts';

export const BrowserTabIdSchema = z.string().min(1).max(256);

export const BrowserGuestRegistrationSchema = z.object({
  tabId: BrowserTabIdSchema,
  workspaceId: WorkspaceIdSchema,
  webContentsId: z.number().int().positive(),
  partition: z.string().min(1).max(256),
  zoom: z.number().min(0.25).max(5),
  colorScheme: z.enum(['system', 'light', 'dark']),
});
export type BrowserGuestRegistration = z.infer<typeof BrowserGuestRegistrationSchema>;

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

export const BrowserAnnotationRectSchema = z.object({
  x: z.number().finite(),
  y: z.number().finite(),
  width: z.number().finite().nonnegative(),
  height: z.number().finite().nonnegative(),
});
export type BrowserAnnotationRect = z.infer<typeof BrowserAnnotationRectSchema>;

export const BrowserAnnotationPointSchema = z.object({
  x: z.number().finite(),
  y: z.number().finite(),
});
export type BrowserAnnotationPoint = z.infer<typeof BrowserAnnotationPointSchema>;

export const BrowserPickedElementSchema = z.object({
  id: z.string().min(1).max(256),
  selector: z.string().min(1).max(4_096),
  tagName: z.string().min(1).max(128),
  htmlPreview: z.string().max(4_096),
  text: z.string().max(2_000),
  componentName: z.string().max(512).nullable(),
  source: z
    .object({
      fileName: z.string().max(4_096).nullable(),
      lineNumber: z.number().int().positive().nullable(),
      columnNumber: z.number().int().positive().nullable(),
    })
    .nullable(),
  styles: z.string().max(16_384),
  rect: BrowserAnnotationRectSchema,
});
export type BrowserPickedElement = z.infer<typeof BrowserPickedElementSchema>;

export const BrowserAnnotationRegionSchema = z.object({
  id: z.string().min(1).max(256),
  rect: BrowserAnnotationRectSchema,
});

export const BrowserAnnotationStrokeSchema = z.object({
  id: z.string().min(1).max(256),
  color: z.string().min(1).max(128),
  width: z.number().positive().max(32),
  points: z.array(BrowserAnnotationPointSchema).max(10_000),
  bounds: BrowserAnnotationRectSchema,
});

export const BrowserAnnotationStyleChangeSchema = z.object({
  targetId: z.string().min(1).max(256),
  selector: z.string().max(4_096).nullable(),
  property: z.string().min(1).max(128),
  previousValue: z.string().max(4_096),
  value: z.string().max(4_096),
});

export const BrowserAnnotationScreenshotSchema = z.object({
  dataUrl: z.string().min(1),
  width: z.number().int().positive(),
  height: z.number().int().positive(),
  cropRect: BrowserAnnotationRectSchema,
});

export const BrowserAnnotationSchema = z.object({
  id: z.string().min(1).max(256),
  pageUrl: z.string().max(16_384),
  pageTitle: z.string().max(2_000).nullable(),
  comment: z.string().max(16_384),
  elements: z.array(BrowserPickedElementSchema).max(100),
  regions: z.array(BrowserAnnotationRegionSchema).max(100),
  strokes: z.array(BrowserAnnotationStrokeSchema).max(100),
  styleChanges: z.array(BrowserAnnotationStyleChangeSchema).max(1_000),
  screenshot: BrowserAnnotationScreenshotSchema.nullable(),
  createdAt: z.string().datetime(),
});
export type BrowserAnnotation = z.infer<typeof BrowserAnnotationSchema>;

export const BrowserAnnotationThemeSchema = z
  .record(
    z
      .string()
      .regex(/^--[A-Za-z0-9_-]+$/)
      .max(64),
    z.string().max(256),
  )
  .refine((value) => Object.keys(value).length <= 128);

export const BrowserPickInputSchema = z.object({
  tabId: BrowserTabIdSchema,
  locale: z.enum(['en', 'zh-CN']),
  theme: BrowserAnnotationThemeSchema,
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
