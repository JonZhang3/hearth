import { PluginOwnerSchema, PluginSummarySchema } from './plugins.ts';
import { z } from 'zod';
import { BrowserAnnotationSchema } from './browser-annotation.ts';

/** Limits image uploads before they cross the desktop transport boundary. */
export const CHAT_IMAGE_MAX_BYTES = 10 * 1024 * 1024;
export const CHAT_DRAFT_MAX_IMAGES = 8;
export const CHAT_FILE_MAX_BYTES = 50 * 1024 * 1024;
export const ChatImageSchema = z.object({
  id: z.string().uuid(),
  name: z.string().min(1).max(255),
  mimeType: z.enum(['image/png', 'image/jpeg', 'image/gif', 'image/webp']),
  sizeBytes: z.number().int().positive().max(CHAT_IMAGE_MAX_BYTES),
});
export type ChatImage = z.infer<typeof ChatImageSchema>;

/** Metadata for one Runtime-owned file attachment; its absolute path never crosses into Renderer state. */
export const ChatFileSchema = z.object({
  id: z.string().uuid(),
  name: z.string().min(1).max(255),
  mimeType: z.string().min(1).max(255),
  sizeBytes: z.number().int().nonnegative().max(CHAT_FILE_MAX_BYTES),
});
export type ChatFile = z.infer<typeof ChatFileSchema>;

/** Result of importing a native file selection, split by Provider delivery semantics. */
/** Transfers native attachments without interpreting a desktop path on another host. */
export const ChatAttachmentUploadInputSchema = z.object({
  threadId: z.string().min(1).brand<'ThreadId'>(),
  uploadId: z.uuid(),
  name: z
    .string()
    .min(1)
    .max(255)
    .refine((name) => !/[\\/]/.test(name)),
  totalBytes: z.number().int().min(0).max(CHAT_FILE_MAX_BYTES),
  offset: z.number().int().min(0).max(CHAT_FILE_MAX_BYTES),
  data: z.string().max(349528),
  finish: z.boolean(),
  imageCapacity: z.number().int().min(0).max(8),
});
export type ChatAttachmentUploadInput = z.infer<typeof ChatAttachmentUploadInputSchema>;

export const ChatAttachmentImportResultSchema = z.object({
  images: z.array(ChatImageSchema),
  files: z.array(ChatFileSchema),
});
export type ChatAttachmentImportResult = z.infer<typeof ChatAttachmentImportResultSchema>;

/** Immutable context selected by the user, scoped to the owning conversation. */
export const ChatContextSchema = z.object({
  id: z.string().uuid(),
  kind: z.enum(['file', 'skill', 'terminal', 'browser', 'review']),
  label: z.string().min(1).max(512),
  text: z.string().max(256 * 1024),
  pathKind: z.enum(['file', 'directory']).optional(),
  browserAnnotation: z
    .object({
      comment: z.string().max(16_384),
      targetLabel: z.string().min(1).max(512),
      baseText: z.string().max(64_000),
      imageId: z.string().uuid().optional(),
      sourceTabId: z.string().min(1).max(256).optional(),
      selection: BrowserAnnotationSchema.omit({ screenshot: true }).optional(),
      pageUrl: z.string().max(16_384).optional(),
      pageTitle: z.string().max(2_000).optional(),
      viewport: z
        .object({ width: z.number().int().positive(), height: z.number().int().positive() })
        .optional(),
    })
    .optional(),
});
export type ChatContext = z.infer<typeof ChatContextSchema>;

/** Versioned product document; editor-private node state is deliberately excluded. */
export const ChatDraftDocumentSchema = z.object({
  version: z.literal(1),
  contexts: z.array(ChatContextSchema).max(100),
  images: z.array(ChatImageSchema).max(CHAT_DRAFT_MAX_IMAGES),
  files: z.array(ChatFileSchema).optional(),
  inlineReferences: z
    .object({
      version: z.literal(1),
      ranges: z
        .array(
          z.object({
            contextId: z.string().uuid(),
            start: z.number().int().nonnegative(),
            end: z.number().int().positive(),
          }),
        )
        .max(100),
    })
    .optional(),
  /** Semantic Skill spans survive submission without persisting editor-private state. */
  inlineSkills: z
    .array(
      z.object({
        invocation: z.string().min(1).max(256),
        start: z.number().int().nonnegative(),
        end: z.number().int().positive(),
      }),
    )
    .max(100)
    .optional(),
  sourcePlan: z
    .object({
      threadId: z.string().min(1),
      messageId: z.string().min(1),
      requestId: z.string().min(1).optional(),
    })
    .optional(),
  nativeCommand: z.string().min(1).max(256).optional(),
  interactions: z
    .record(
      z.string(),
      z.object({
        answers: z.record(
          z.string(),
          z.object({ selected: z.array(z.string()), custom: z.string().optional() }),
        ),
        step: z.number().int().nonnegative(),
      }),
    )
    .optional(),
});
export type ChatDraftDocument = z.infer<typeof ChatDraftDocumentSchema>;

/** Images supplied to a Provider only after Runtime has resolved owned attachments. */
export const ProviderImageInputSchema = z.object({
  mimeType: ChatImageSchema.shape.mimeType,
  data: z.string().max(Math.ceil(CHAT_IMAGE_MAX_BYTES / 3) * 4),
});
export type ProviderImageInput = z.infer<typeof ProviderImageInputSchema>;

const ChatResourceBaseSchema = z.object({
  name: z.string().min(1),
  description: z.string(),
  argumentHint: z.string().optional(),
});

/** Normalized discoverable resources used by the Composer command menu. */
export const ChatResourceSchema = z.discriminatedUnion('kind', [
  ChatResourceBaseSchema.extend({
    kind: z.literal('skill'),
    quickAction: z.literal('simplify').optional(),
    pluginOwner: PluginOwnerSchema.optional(),
    displayName: z.string().optional(),
    icon: PluginSummarySchema.shape.icon,
    // Native command discovery may identify a Skill without exposing its installation scope.
    scope: z.enum(['project', 'personal', 'plugin', 'builtin', 'managed']).optional(),
    execution: z.enum(['file', 'native']),
    invocation: z.string().trim().min(1),
    aliases: z.array(z.string().trim().min(1)).optional(),
  }),
  ChatResourceBaseSchema.extend({
    kind: z.literal('command'),
    source: z.enum(['command', 'mcp']).optional(),
    aliases: z.array(z.string().trim().min(1)).optional(),
  }),
  ChatResourceBaseSchema.extend({
    kind: z.literal('agent'),
  }),
]);
export type ChatResource = z.infer<typeof ChatResourceSchema>;

/** Connection state of one MCP server, as surfaced by a Provider that supports `mcp.status`. */
export const ChatMcpServerStatusSchema = z.object({
  name: z.string(),
  status: z.enum(['connected', 'error', 'connecting', 'disconnected']),
  error: z.string().optional(),
});
export type ChatMcpServerStatus = z.infer<typeof ChatMcpServerStatusSchema>;

export const ChatActionSchema = z.discriminatedUnion('action', [
  z.object({ action: z.literal('session.retry') }),
  z.object({ action: z.literal('session.compact') }),
  z.object({
    action: z.literal('image.import'),
    name: z.string().min(1).max(255),
    data: ProviderImageInputSchema.shape.data,
  }),
  z.object({ action: z.literal('image.read'), id: z.string().uuid() }),
  z.object({ action: z.literal('resources') }),
  z.object({ action: z.literal('files.search'), query: z.string().max(512) }),
  z.object({
    action: z.literal('plan.dismiss'),
    messageId: z.string().min(1),
    requestId: z.string().min(1).optional(),
  }),
  z.object({ action: z.literal('mcp.status') }),
]);
export type ChatAction = z.infer<typeof ChatActionSchema>;
export const ChatActionResultSchema = z.discriminatedUnion('action', [
  z.object({ action: z.literal('session.retry'), status: z.enum(['ready', 'blocked']) }),
  z.object({ action: z.literal('session.compact'), status: z.literal('accepted') }),
  z.object({ action: z.literal('image.import'), image: ChatImageSchema }),
  z.object({ action: z.literal('image.read'), image: ProviderImageInputSchema }),
  z.object({
    action: z.literal('resources'),
    resources: z.array(ChatResourceSchema),
    /** Partial discovery keeps local resources available without implying an empty native catalog. */
    providerResourcesUnavailable: z.boolean().optional(),
  }),
  z.object({
    action: z.literal('files.search'),
    paths: z.array(z.string()),
    entries: z
      .array(z.object({ path: z.string(), kind: z.enum(['file', 'directory']) }))
      .optional(),
  }),
  z.object({ action: z.literal('plan.dismiss'), sequence: z.number().int().nonnegative() }),
  z.object({ action: z.literal('mcp.status'), servers: z.array(ChatMcpServerStatusSchema) }),
]);
export type ChatActionResult = z.infer<typeof ChatActionResultSchema>;
