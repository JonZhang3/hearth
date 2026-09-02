import { z } from 'zod';

export const SystemScrollbarVisibilitySchema = z.enum(['always', 'transient']);
export type SystemScrollbarVisibility = z.infer<typeof SystemScrollbarVisibilitySchema>;
