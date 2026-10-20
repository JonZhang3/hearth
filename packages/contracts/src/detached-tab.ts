import { z } from 'zod';
import { ThreadIdSchema } from './provider.ts';
import { WorkspaceIdSchema } from './workspace.ts';

export const DetachedTabTargetSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  tabId: z.string().min(1),
  generation: z.number().int().positive().optional(),
});
export type DetachedTabTarget = z.infer<typeof DetachedTabTargetSchema>;
export const DetachedTabStateSchema = DetachedTabTargetSchema.extend({
  kind: z.enum(['chat', 'terminal']),
  generation: z.number().int().positive(),
  phase: z.enum(['preparing', 'detached', 'returning']),
  visible: z.boolean().optional(),
  /** Carries Chat identity even when the source workbench is displaying another Workspace. */
  threadId: ThreadIdSchema.optional(),
});
export type DetachedTabState = z.infer<typeof DetachedTabStateSchema>;
export const DETACHED_TAB_SIZES = {
  chat: { minimum: { width: 440, height: 480 }, initial: { width: 680, height: 720 } },
  terminal: { minimum: { width: 640, height: 400 }, initial: { width: 960, height: 640 } },
} as const;

const HeaderRectangleSchema = z.object({
  x: z.number().finite(),
  y: z.number().finite(),
  width: z.number().finite().nonnegative(),
  height: z.number().finite().nonnegative(),
});
export const DetachedHeaderRegionsSchema = z.object({
  bounds: HeaderRectangleSchema,
  excluded: z.array(HeaderRectangleSchema).max(16),
});
export type DetachedHeaderRegions = z.infer<typeof DetachedHeaderRegionsSchema>;
