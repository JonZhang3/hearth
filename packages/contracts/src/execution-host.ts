import { z } from 'zod';
import { SshConnectionProfileIdSchema } from './ssh.ts';

/** Identifies where filesystem, Git, and process operations must execute. */
export const ExecutionHostSchema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('local') }),
  z.object({ kind: z.literal('ssh'), connectionProfileId: SshConnectionProfileIdSchema }),
]);
export type ExecutionHost = z.infer<typeof ExecutionHostSchema>;

export const ProjectHostBindingIdSchema = z
  .string()
  .min(1)
  .max(256)
  .brand<'ProjectHostBindingId'>();
export type ProjectHostBindingId = z.infer<typeof ProjectHostBindingIdSchema>;

/** Keys storage and caches by execution host rather than by path alone. */
export function executionHostKey(host: ExecutionHost): string {
  const value = ExecutionHostSchema.parse(host);
  return value.kind === 'local' ? 'local' : `ssh:${value.connectionProfileId}`;
}
