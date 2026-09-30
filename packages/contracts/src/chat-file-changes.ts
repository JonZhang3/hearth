import { z } from 'zod';
import { FileRelativePathSchema } from './file-relative-path.ts';

export const ChatTurnFileChangeSchema = z.object({
  path: FileRelativePathSchema,
  previousPath: FileRelativePathSchema.optional(),
  kind: z.enum(['added', 'modified', 'deleted']),
  additions: z.number().int().nonnegative().nullable(),
  deletions: z.number().int().nonnegative().nullable(),
  activityId: z.string().min(1).optional(),
});
export type ChatTurnFileChange = z.infer<typeof ChatTurnFileChangeSchema>;

export const ChatTurnFileSummarySchema = z.object({
  turnId: z.string().min(1).brand<'TurnId'>(),
  messageId: z.string().min(1).brand<'ChatMessageId'>().optional(),
  assistantMessageId: z.string().min(1).brand<'ChatMessageId'>().optional(),
  source: z.enum(['checkpoint', 'provider']),
  files: z.array(ChatTurnFileChangeSchema).max(1_000),
  state: z.enum(['pending', 'ready', 'failed']).optional(),
  truncated: z.boolean().optional(),
  canRetry: z.boolean().optional(),
  canUndo: z.boolean().optional(),
  undoState: z.enum(['available', 'pending', 'done']).optional(),
});
export type ChatTurnFileSummary = z.infer<typeof ChatTurnFileSummarySchema>;
