import { z } from 'zod';

const SafeSshTextSchema = z
  .string()
  .min(1)
  .max(4096)
  .refine((value) => !value.includes('\0') && !/[\r\n]/.test(value), {
    message: 'SSH values cannot contain control line breaks.',
  });

export const SshConnectionProfileIdSchema = z.string().min(1).brand<'SshConnectionProfileId'>();
export type SshConnectionProfileId = z.infer<typeof SshConnectionProfileIdSchema>;

export const SshTargetSourceSchema = z.enum(['ssh-config', 'manual']);
export type SshTargetSource = z.infer<typeof SshTargetSourceSchema>;

const SshTargetFieldsSchema = z.object({
  id: SshConnectionProfileIdSchema,
  label: SafeSshTextSchema,
  source: SshTargetSourceSchema,
  configHost: SafeSshTextSchema.optional(),
  host: SafeSshTextSchema,
  port: z.number().int().min(1).max(65535),
  username: SafeSshTextSchema,
  identityFile: SafeSshTextSchema.optional(),
  identityAgent: SafeSshTextSchema.optional(),
  identitiesOnly: z.boolean().optional(),
  gssapiAuthentication: z.boolean().optional(),
  proxyCommand: SafeSshTextSchema.optional(),
  proxyJump: SafeSshTextSchema.optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export const SshTargetSchema = SshTargetFieldsSchema.superRefine((value, context) => {
  if (value.source === 'ssh-config' && !value.configHost) {
    context.addIssue({
      code: 'custom',
      path: ['configHost'],
      message: 'OpenSSH config-backed targets require configHost.',
    });
  }
});
export type SshTarget = z.infer<typeof SshTargetSchema>;

export const SshTargetCreateSchema = SshTargetFieldsSchema.omit({
  id: true,
  createdAt: true,
  updatedAt: true,
}).superRefine((value, context) => {
  if (value.source === 'ssh-config' && !value.configHost) {
    context.addIssue({
      code: 'custom',
      path: ['configHost'],
      message: 'OpenSSH config-backed targets require configHost.',
    });
  }
});
export type SshTargetCreate = z.infer<typeof SshTargetCreateSchema>;

export const SshTargetUpdateSchema = SshTargetFieldsSchema.omit({
  id: true,
  createdAt: true,
  updatedAt: true,
}).partial();
export type SshTargetUpdate = z.infer<typeof SshTargetUpdateSchema>;

export const SshConfigHostSummarySchema = z.object({
  alias: SafeSshTextSchema,
  hostname: SafeSshTextSchema,
  port: z.number().int().min(1).max(65535),
  username: SafeSshTextSchema,
  identityFile: SafeSshTextSchema.optional(),
  proxyCommand: SafeSshTextSchema.optional(),
  proxyJump: SafeSshTextSchema.optional(),
  alreadyImported: z.boolean(),
});
export type SshConfigHostSummary = z.infer<typeof SshConfigHostSummarySchema>;

export const SshConfigHostListResultSchema = z.object({
  hosts: z.array(SshConfigHostSummarySchema).max(100),
  matchCount: z.number().int().nonnegative(),
  totalHostCount: z.number().int().nonnegative(),
  hasMore: z.boolean(),
});
export type SshConfigHostListResult = z.infer<typeof SshConfigHostListResultSchema>;

export const SshResolvedConfigSchema = z.object({
  hostname: SafeSshTextSchema,
  user: SafeSshTextSchema.optional(),
  port: z.number().int().min(1).max(65535),
  identityFiles: z.array(SafeSshTextSchema),
  identityAgent: SafeSshTextSchema.optional(),
  identitiesOnly: z.boolean(),
  forwardAgent: z.boolean(),
  gssapiAuthentication: z.boolean().optional(),
  proxyCommand: SafeSshTextSchema.optional(),
  proxyJump: SafeSshTextSchema.optional(),
  controlMaster: z.string(),
  controlPath: SafeSshTextSchema.optional(),
  controlPersist: z.string(),
  userKnownHostsFiles: z.array(SafeSshTextSchema),
  globalKnownHostsFiles: z.array(SafeSshTextSchema),
  strictHostKeyChecking: z.string(),
});
export type SshResolvedConfig = z.infer<typeof SshResolvedConfigSchema>;
