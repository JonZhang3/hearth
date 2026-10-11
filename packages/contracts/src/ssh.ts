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
  hostKeyAlias: SafeSshTextSchema.optional(),
});
export type SshResolvedConfig = z.infer<typeof SshResolvedConfigSchema>;

export const SshConnectionStateSchema = z.object({
  connectionProfileId: SshConnectionProfileIdSchema,
  generation: z.string().uuid(),
  status: z.enum(['connecting', 'connected', 'disconnected', 'error']),
  transport: z.enum(['ssh2', 'openssh']).optional(),
  error: z.object({ code: z.string(), message: z.string() }).optional(),
});
export type SshConnectionState = z.infer<typeof SshConnectionStateSchema>;

export const SshPromptSchema = z.object({
  id: z.string().uuid(),
  connectionProfileId: SshConnectionProfileIdSchema,
  generation: z.string().uuid(),
  kind: z.enum(['host-key', 'password', 'passphrase', 'challenge']),
  message: z.string().max(8192),
  fingerprint: z.string().max(256).optional(),
  algorithm: z.string().max(256).optional(),
});
export type SshPrompt = z.infer<typeof SshPromptSchema>;
export const SshPromptAnswerSchema = z.object({
  id: z.string().uuid(),
  generation: z.string().uuid(),
  accepted: z.boolean(),
  value: z.string().max(8192).optional(),
});
export type SshPromptAnswer = z.infer<typeof SshPromptAnswerSchema>;
/** Non-secret progress and authorization metadata; private-key paths never cross the bridge. */
export const SshPasswordlessAuthorizationSchema = z.object({
  id: z.string().uuid(),
  connectionProfileId: SshConnectionProfileIdSchema,
  host: SafeSshTextSchema,
  port: z.number().int().min(1).max(65535),
  username: SafeSshTextSchema,
  fingerprint: z.string().max(256).optional(),
  enabled: z.boolean(),
  status: z.enum(['configuring', 'configured', 'failed', 'disabled', 'revoking', 'revoke-failed']),
  phase: z
    .enum(['tools', 'key', 'authentication', 'deployment', 'verification', 'revocation'])
    .optional(),
  operationId: z.string().uuid().optional(),
  remoteMayContainKey: z.boolean(),
  error: z.object({ code: z.string(), message: z.string() }).optional(),
});
export type SshPasswordlessAuthorization = z.infer<typeof SshPasswordlessAuthorizationSchema>;
export const SshPasswordlessStartSchema = z.object({
  id: SshConnectionProfileIdSchema,
  action: z.enum(['configure', 'revoke']),
  authorizationId: z.string().uuid().optional(),
});
export type SshPasswordlessStart = z.infer<typeof SshPasswordlessStartSchema>;
export const SshPasswordlessOperationSchema = z.object({ operationId: z.string().uuid() });

export const SshConnectionEventSchema = z.union([
  z.object({
    type: z.literal('ssh.passwordless'),
    operationId: z.string().uuid().optional(),
    authorizations: z.array(SshPasswordlessAuthorizationSchema),
  }),
  z.object({
    type: z.literal('ssh.workspace.status'),
    checking: z.boolean().optional(),
    workspaceId: z.string().min(1).brand<'WorkspaceId'>(),
    connectionProfileId: SshConnectionProfileIdSchema,
    error: z.object({ code: z.string(), message: z.string() }).nullable(),
  }),
  z.object({ type: z.literal('ssh.connection'), state: SshConnectionStateSchema }),
  z.object({ type: z.literal('ssh.prompt'), prompt: SshPromptSchema }),
  z.object({ type: z.literal('ssh.prompt.closed'), id: z.string().uuid() }),
]);

export const SshPortForwardSchema = z.object({
  id: z.string().uuid(),
  connectionProfileId: SshConnectionProfileIdSchema,
  localPort: z.number().int().min(1).max(65535),
  remoteHost: z
    .string()
    .min(1)
    .max(253)
    .regex(/^[A-Za-z0-9_.:-]+$/),
  remotePort: z.number().int().min(1).max(65535),
});
export type SshPortForward = z.infer<typeof SshPortForwardSchema>;

export type SshConnectionEvent = z.infer<typeof SshConnectionEventSchema>;
