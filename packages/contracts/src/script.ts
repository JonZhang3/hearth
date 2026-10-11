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

export const ScriptDefinitionSchema = z.object({
  id: ScriptIdSchema,
  projectId: ProjectIdSchema,
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ScriptDefinition = z.infer<typeof ScriptDefinitionSchema>;

export const ScriptCreateInputSchema = z.object({
  projectId: ProjectIdSchema,
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
});
export type ScriptCreateInput = z.infer<typeof ScriptCreateInputSchema>;

export const ScriptUpdateInputSchema = z.object({
  scriptId: ScriptIdSchema,
  name: ScriptNameSchema,
  command: ScriptCommandSchema,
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
