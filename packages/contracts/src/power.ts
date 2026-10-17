import { z } from 'zod';

/** Device-local preferences; enabling a preference does not prove OS enforcement. */
export const PowerPreferencesSchema = z
  .object({
    preventSleep: z.boolean(),
    keepAwakeOnLidClose: z.boolean(),
  })
  .strict();
export const PowerPreferencesPatchSchema = PowerPreferencesSchema.partial();
export type PowerPreferences = z.infer<typeof PowerPreferencesSchema>;
export type PowerPreferencesPatch = z.infer<typeof PowerPreferencesPatchSchema>;
export const PowerRequestSchema = z.object({
  state: z.enum(['off', 'waiting', 'requesting', 'requested', 'failed', 'unsupported']),
  error: z.enum(['unavailable', 'permission', 'service', 'release', 'sync']).nullable(),
});
export type PowerRequest = z.infer<typeof PowerRequestSchema>;
export const PowerStatusSchema = z.object({
  revision: z.number().int().nonnegative(),
  preferences: PowerPreferencesSchema,
  platform: z.enum(['darwin', 'win32', 'linux', 'other']),
  workingAgentCount: z.number().int().nonnegative(),
  sleep: PowerRequestSchema,
  lid: PowerRequestSchema,
});
export type PowerStatus = z.infer<typeof PowerStatusSchema>;
