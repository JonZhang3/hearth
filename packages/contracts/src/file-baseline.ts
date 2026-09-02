import { z } from 'zod';

/** Identifies the lightweight disk state that a conditional text write may replace. */
export const FileDiskBaselineSchema = z.discriminatedUnion('kind', [
  z.object({
    kind: z.literal('existing'),
    mtime: z.number().finite().nonnegative(),
    size: z.number().int().nonnegative(),
    etag: z.string().min(1),
  }),
  z.object({ kind: z.literal('missing') }),
]);
export type FileDiskBaseline = z.infer<typeof FileDiskBaselineSchema>;
