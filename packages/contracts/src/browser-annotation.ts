import { z } from 'zod';

export const BrowserTabIdSchema = z.string().min(1).max(256);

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
  domSelector: z.string().min(1).max(4_096).optional(),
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
  sourceTabId: BrowserTabIdSchema.optional(),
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
