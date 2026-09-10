import { z } from 'zod';

/** Shared lifecycle vocabulary used by Chat and Provider CLI Agent surfaces. */
export const AgentActivitySchema = z.enum([
  'idle',
  'connecting',
  'working',
  'waiting-permission',
  'waiting-input',
  'plan-ready',
  'done',
  'interrupted',
  'failed',
  'unknown',
]);
export type AgentActivity = z.infer<typeof AgentActivitySchema>;
