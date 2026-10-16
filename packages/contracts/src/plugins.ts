import { z } from 'zod';

export const PluginOwnerSchema = z.object({ pluginId: z.string(), componentId: z.string() });
export const PluginCategorySchema = z.enum(['development', 'productivity', 'design', 'other']);
export const PluginSummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  /** Human-readable label; name remains the stable native plugin identifier. */
  displayName: z.string().optional(),
  category: PluginCategorySchema.optional(),
  /** Bundled PNG data, resolved on the execution host rather than a native file path. */
  icon: z
    .string()
    .regex(/^data:image\/png;base64,[A-Za-z0-9+/]+={0,2}$/)
    .optional(),
  description: z.string(),
  version: z.string(),
  license: z.string().optional(),
  origin: z.literal('bundled'),
  enabled: z.boolean(),
  components: z.array(
    z.object({
      id: z.string(),
      kind: z.literal('skill'),
      invocation: z.string(),
      quickAction: z.literal('simplify').optional(),
    }),
  ),
});
export const PluginDetailSchema = PluginSummarySchema.extend({
  markdown: z.string(),
  licenseText: z.string().optional(),
  upstream: z.string().optional(),
});
export const PluginSetEnabledSchema = z
  .object({ pluginId: z.string().min(1), enabled: z.boolean() })
  .strict();
/** A desktop owns its policy; relay clients never write shared remote preferences. */
export const PluginPolicySchema = z.object({
  owner: z.string().min(1).max(128),
  revision: z.number().int().nonnegative(),
  disabled: z.array(z.string()).max(1000),
});
export type PluginSummary = z.infer<typeof PluginSummarySchema>;
export type PluginDetail = z.infer<typeof PluginDetailSchema>;
export type PluginPolicy = z.infer<typeof PluginPolicySchema>;
