import { z } from 'zod';

/** Desktop update state is Main-owned; sequence orders push events and hydration snapshots. */
export const AppUpdateSnapshotSchema = z.object({
  sequence: z.number().int().nonnegative(),
  currentVersion: z.string(),
  mode: z.enum(['automatic', 'manual', 'disabled']),
  phase: z.enum([
    'idle',
    'checking',
    'up-to-date',
    'available',
    'downloading',
    'preparing',
    'ready',
    'installing',
    'error',
  ]),
  version: z.string().nullable(),
  releaseUrl: z.string().url().nullable(),
  progress: z
    .object({
      percent: z.number().min(0).max(100),
      transferred: z.number().nonnegative(),
      total: z.number().nonnegative(),
      bytesPerSecond: z.number().nonnegative(),
    })
    .nullable(),
  error: z
    .object({
      code: z.enum([
        'check',
        'download',
        'prepare',
        'install',
        'renderer-unavailable',
        'restart-required',
      ]),
      message: z.string(),
      retryAction: z.enum(['check', 'download', 'install']).nullable(),
    })
    .nullable(),
  lastCheckedAt: z.number().nullable(),
});
export type AppUpdateSnapshot = z.infer<typeof AppUpdateSnapshotSchema>;
export type AppUpdateProgress = NonNullable<AppUpdateSnapshot['progress']>;
