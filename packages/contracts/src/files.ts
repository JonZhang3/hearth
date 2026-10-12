import { z } from 'zod';

import { FileDiskBaselineSchema } from './file-baseline.ts';
import { WorkspaceIdSchema } from './workspace.ts';

import { FileRelativePathSchema } from './file-relative-path.ts';
export { FileRelativePathSchema, type FileRelativePath } from './file-relative-path.ts';

export const FileReferenceResolutionSchema = z.object({
  requestedPath: FileRelativePathSchema,
  resolvedPath: FileRelativePathSchema.nullable(),
  pathKind: z.enum(['file', 'directory']).optional(),
});
export type FileReferenceResolution = z.infer<typeof FileReferenceResolutionSchema>;

/** Native path classification only; does not grant file-content access. */
export const ExternalPathMetadataSchema = z.object({
  path: z.string().min(1).max(32_768),
  pathKind: z.enum(['file', 'directory']).nullable(),
});
export type ExternalPathMetadata = z.infer<typeof ExternalPathMetadataSchema>;
export const ExternalPathInspectInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  paths: z
    .array(
      z
        .string()
        .min(1)
        .max(32_768)
        .refine((value) => !value.includes('\0')),
    )
    .max(100),
});

export const FileEntryNameSchema = z
  .string()
  .min(1)
  .max(255)
  .refine(
    (value) =>
      value !== '.' &&
      value !== '..' &&
      !value.includes('/') &&
      !value.includes('\\') &&
      !value.includes('\0'),
    { message: 'File name must be one direct path segment.' },
  );
export type FileEntryName = z.infer<typeof FileEntryNameSchema>;

export const FileEntryKindSchema = z.enum(['directory', 'file', 'symlink']);
export type FileEntryKind = z.infer<typeof FileEntryKindSchema>;

export const DirectoryEntrySchema = z.object({
  name: z.string().min(1),
  relativePath: FileRelativePathSchema,
  kind: FileEntryKindSchema,
  ignored: z.boolean(),
  size: z.number().int().nonnegative().optional(),
  modifiedAt: z.string().datetime().optional(),
});
export type DirectoryEntry = z.infer<typeof DirectoryEntrySchema>;

export const FileSearchInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  query: z.string().trim().min(1).max(256),
  limit: z.number().int().min(1).max(50).default(40),
});
export type FileSearchInput = z.infer<typeof FileSearchInputSchema>;

export const FileSearchResultSchema = z.object({
  matches: z.array(FileRelativePathSchema).max(50),
  incomplete: z.boolean(),
});
export type FileSearchResult = z.infer<typeof FileSearchResultSchema>;

const FileReadBaseSchema = z.object({
  relativePath: FileRelativePathSchema,
  size: z.number().int().nonnegative(),
  mtime: z.number().finite().nonnegative(),
  modifiedAt: z.string().datetime(),
  etag: z.string().min(1),
});

export const FileReadResultSchema = z.discriminatedUnion('kind', [
  FileReadBaseSchema.extend({ kind: z.literal('text'), content: z.string() }),
  FileReadBaseSchema.extend({
    kind: z.literal('binary-preview'),
    mimeType: z.string().min(1),
  }),
  FileReadBaseSchema.extend({ kind: z.literal('unsupported-binary') }),
]);
export type FileReadResult = z.infer<typeof FileReadResultSchema>;

export const FILE_PREVIEW_CHUNK_BYTES = 1024 * 1024;
export const FilePreviewResourceSchema = z.object({
  resourceId: z.string().uuid(),
  size: z.number().int().nonnegative(),
  mimeType: z.string().min(1),
  version: z.string().min(1),
});
export type FilePreviewResource = z.infer<typeof FilePreviewResourceSchema>;
export const FilePreviewOpenInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  relativePath: FileRelativePathSchema,
});
export const FilePreviewReadInputSchema = z.object({
  resourceId: z.string().uuid(),
  version: z.string().min(1),
  offset: z.number().int().nonnegative(),
  length: z.number().int().min(1).max(FILE_PREVIEW_CHUNK_BYTES),
});
export const FilePreviewCloseInputSchema = z.object({ resourceId: z.string().uuid() });
export type FilePreviewReadInput = z.infer<typeof FilePreviewReadInputSchema>;

export const FileWriteResultSchema = z.object({
  relativePath: FileRelativePathSchema,
  size: z.number().int().nonnegative(),
  mtime: z.number().finite().nonnegative(),
  modifiedAt: z.string().datetime(),
  etag: z.string().min(1),
});
export type FileWriteResult = z.infer<typeof FileWriteResultSchema>;

export const FileConditionalWriteResultSchema = z.discriminatedUnion('status', [
  z.object({ status: z.literal('saved'), result: FileWriteResultSchema }),
  z.object({ status: z.literal('conflict'), baseline: FileDiskBaselineSchema }),
]);
export type FileConditionalWriteResult = z.infer<typeof FileConditionalWriteResultSchema>;

export const FileMutationResultSchema = z.object({
  relativePath: FileRelativePathSchema,
  kind: FileEntryKindSchema,
});
export type FileMutationResult = z.infer<typeof FileMutationResultSchema>;

export const FileRenameResultSchema = FileMutationResultSchema.extend({
  previousRelativePath: FileRelativePathSchema,
});
export type FileRenameResult = z.infer<typeof FileRenameResultSchema>;

export const FileOperationFailureReasonSchema = z.enum(['entry-exists', 'failed']);
export type FileOperationFailureReason = z.infer<typeof FileOperationFailureReasonSchema>;

const FileOperationFailureSchema = z.object({
  ok: z.literal(false),
  reason: FileOperationFailureReasonSchema,
});

export const FileCreateOutcomeSchema = z.discriminatedUnion('ok', [
  z.object({ ok: z.literal(true), result: FileMutationResultSchema }),
  FileOperationFailureSchema,
]);
export type FileCreateOutcome = z.infer<typeof FileCreateOutcomeSchema>;

export const FileRenameOutcomeSchema = z.discriminatedUnion('ok', [
  z.object({ ok: z.literal(true), result: FileRenameResultSchema }),
  FileOperationFailureSchema,
]);
export type FileRenameOutcome = z.infer<typeof FileRenameOutcomeSchema>;

export const NativeFileTargetSchema = z.object({
  absolutePath: z.string().min(1).max(32_768),
  kind: FileEntryKindSchema,
});
export type NativeFileTarget = z.infer<typeof NativeFileTargetSchema>;

export const FileChangedEventSchema = z.object({
  eventId: z.string().min(1),
  type: z.literal('files.changed'),
  createdAt: z.string().datetime(),
  workspaceId: WorkspaceIdSchema,
  origin: z.enum(['watch', 'lifecycle']).optional(),
  overflow: z.boolean(),
  changes: z
    .array(
      z.object({
        relativePath: FileRelativePathSchema,
        change: z.enum(['created', 'changed', 'deleted']),
        isDirectory: z.boolean().optional(),
      }),
    )
    .max(5_000),
});
export type FileChangedEvent = z.infer<typeof FileChangedEventSchema>;

export const NotebookRunResultSchema = z.object({
  stdout: z.string(),
  stderr: z.string(),
  exitCode: z.number().int().nullable(),
  error: z.string().optional(),
});
export type NotebookRunResult = z.infer<typeof NotebookRunResultSchema>;

/** Window-owned read-only access granted by Main after a user opens an external reference. */
export const ExternalFileAccessSchema = z.object({
  accessId: z.string().uuid(),
  absolutePath: z.string().min(1).max(32_768),
  result: FileReadResultSchema,
});
export type ExternalFileAccess = z.infer<typeof ExternalFileAccessSchema>;
export const ExternalFileOpenInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  absolutePath: z
    .string()
    .min(1)
    .max(32_768)
    .refine((value) => !value.includes('\0')),
});
export const ExternalFileAccessInputSchema = z.object({ accessId: z.string().uuid() });
