import { z } from 'zod';
import { ProjectIdSchema, WorkspaceIdSchema } from './workspace.ts';

/** A shortcut identity, independent of its position in either Sidebar region. */
export const SidebarTargetSchema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('project'), id: ProjectIdSchema }),
  z.object({ kind: z.literal('workspace'), id: WorkspaceIdSchema }),
]);
export type SidebarTarget = z.infer<typeof SidebarTargetSchema>;
export const SidebarStateSchema = z.object({
  projectOrder: z.array(ProjectIdSchema),
  workspaceOrders: z.record(z.string(), z.array(WorkspaceIdSchema)),
  pins: z.array(z.object({ target: SidebarTargetSchema })),
});
export type SidebarState = z.infer<typeof SidebarStateSchema>;
export const SidebarPinInputSchema = z.object({ target: SidebarTargetSchema, pinned: z.boolean() });
export type SidebarPinInput = z.infer<typeof SidebarPinInputSchema>;
/** Null anchors append; tree moves must stay within the same sibling list. */
export const SidebarMoveInputSchema = z.object({
  region: z.enum(['tree', 'pins']),
  target: SidebarTargetSchema,
  before: SidebarTargetSchema.nullable(),
});
export type SidebarMoveInput = z.infer<typeof SidebarMoveInputSchema>;
export const sidebarTargetKey = (target: SidebarTarget): string => `${target.kind}:${target.id}`;
