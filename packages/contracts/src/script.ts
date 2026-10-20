import { z } from 'zod';
import { ExecutionHostSchema } from './execution-host.ts';
import {
  ProjectIdSchema,
  WorkspaceIdSchema,
  WorkspaceSessionSchema,
  WorkspaceTabGroupIdSchema,
} from './workspace.ts';
import { TerminalPaneIdSchema, TerminalSessionIdSchema, TerminalTabIdSchema } from './terminal.ts';
import { unicodeTextSchema } from './unicode-text.ts';

export const ScriptIdSchema = z.string().uuid().brand<'ScriptId'>();
export type ScriptId = z.infer<typeof ScriptIdSchema>;
export const ScriptRunIdSchema = z.string().uuid().brand<'ScriptRunId'>();
export type ScriptRunId = z.infer<typeof ScriptRunIdSchema>;

export const ScriptNameSchema = unicodeTextSchema(80, 'Command name');
export const ScriptCommandSchema = unicodeTextSchema(4_000, 'Command');

/** Portable directory relative to the executing Workspace, never an absolute host path. */
export const ScriptWorkingDirectorySchema = z
  .string()
  .max(1024)
  .refine(
    (value) =>
      !/^[\\/]|^[A-Za-z]:|[\x00-\x1f\x7f]/u.test(value) && !value.split(/[\\/]/u).includes('..'),
    'Working directory must stay inside the Workspace.',
  )
  .transform(
    (value) =>
      value
        .replaceAll('\\', '/')
        .split('/')
        .filter((part) => part && part !== '.')
        .join('/') || '.',
  );

export const ScriptDefinitionSchema = z.object({
  id: ScriptIdSchema,
  projectId: ProjectIdSchema,
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
  workingDirectory: ScriptWorkingDirectorySchema.optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ScriptDefinition = z.infer<typeof ScriptDefinitionSchema>;

export const ScriptCreateInputSchema = z.object({
  projectId: ProjectIdSchema,
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
  workingDirectory: ScriptWorkingDirectorySchema.optional(),
});
export type ScriptCreateInput = z.infer<typeof ScriptCreateInputSchema>;

export const ScriptUpdateInputSchema = z.object({
  scriptId: ScriptIdSchema,
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
  workingDirectory: ScriptWorkingDirectorySchema.optional(),
});
export type ScriptUpdateInput = z.infer<typeof ScriptUpdateInputSchema>;

export const ScriptRunStateSchema = z.enum(['starting', 'running', 'stopping']);
export type ScriptRunState = z.infer<typeof ScriptRunStateSchema>;
export const ScriptRunSchema = z.object({
  id: ScriptRunIdSchema,
  scriptId: ScriptIdSchema,
  projectId: ProjectIdSchema,
  workspaceId: WorkspaceIdSchema,
  name: ScriptNameSchema,
  state: ScriptRunStateSchema,
  tabId: TerminalTabIdSchema,
  paneId: TerminalPaneIdSchema,
  sessionId: TerminalSessionIdSchema.optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ScriptRun = z.infer<typeof ScriptRunSchema>;

export const ScriptRunInputSchema = z.object({
  scriptId: ScriptIdSchema,
  workspaceId: WorkspaceIdSchema,
  targetGroupId: WorkspaceTabGroupIdSchema,
  /** Host-translated Project command definition for execution on another host. */
  definition: ScriptDefinitionSchema.optional(),
});
export type ScriptRunInput = z.infer<typeof ScriptRunInputSchema>;

export const ScriptRunResultSchema = z.object({
  disposition: z.enum(['created', 'existing']),
  run: ScriptRunSchema,
  workspaceSession: WorkspaceSessionSchema,
});
export type ScriptRunResult = z.infer<typeof ScriptRunResultSchema>;

export const ScriptStopResultSchema = z.object({
  status: z.enum(['stopped', 'still-running', 'not-running']),
});
export type ScriptStopResult = z.infer<typeof ScriptStopResultSchema>;

export const ScriptRunsChangedEventSchema = z.object({
  type: z.literal('script.runs.changed'),
  eventId: z.string().uuid(),
  createdAt: z.string().datetime(),
  host: ExecutionHostSchema.optional(),
  runs: z.array(ScriptRunSchema).max(100),
});
export type ScriptRunsChangedEvent = z.infer<typeof ScriptRunsChangedEventSchema>;

export const ScriptCreateManyInputSchema = z.object({
  projectId: ProjectIdSchema,
  items: z
    .array(ScriptCreateInputSchema.omit({ projectId: true }))
    .min(1)
    .max(1000),
});
export type ScriptCreateManyInput = z.infer<typeof ScriptCreateManyInputSchema>;
export const ScriptCreateManyResultSchema = z.object({
  created: z.array(ScriptDefinitionSchema),
  skipped: z.number().int().nonnegative(),
});
export type ScriptCreateManyResult = z.infer<typeof ScriptCreateManyResultSchema>;
export const ScriptDiscoveryCandidateSchema = z.object({
  id: z.string(),
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
  workingDirectory: ScriptWorkingDirectorySchema,
  ecosystem: z.string(),
  sources: z.array(z.string()),
  kind: z.enum(['defined', 'suggested']),
  notes: z.array(z.enum(['environment', 'inferred', 'dynamic', 'parameters', 'platform'])),
  needsInput: z.boolean(),
  alternatives: z.array(z.object({ label: z.string(), command: ScriptCommandSchema })).optional(),
});
export type ScriptDiscoveryCandidate = z.infer<typeof ScriptDiscoveryCandidateSchema>;
export const ScriptDiscoverInputSchema = z.object({ workspaceId: WorkspaceIdSchema });
export const ScriptDiscoverResultSchema = z.object({
  candidates: z.array(ScriptDiscoveryCandidateSchema).max(1000),
  diagnostics: z
    .array(
      z.object({
        path: z.string(),
        code: z.enum(['parse', 'limit', 'unsupported', 'outside', 'unreadable']),
      }),
    )
    .max(100),
  truncated: z.boolean(),
});
export type ScriptDiscoverResult = z.infer<typeof ScriptDiscoverResultSchema>;
