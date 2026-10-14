import { z } from 'zod';
import { ProviderInstanceIdSchema, type ProviderKind } from './provider.ts';

const values = z.record(z.string().min(1), z.string());
export const DEFAULT_MCP_WORKING_DIRECTORY = '~/hearth/mcp';
const environmentName = z
  .string()
  .trim()
  .regex(/^[A-Za-z_][A-Za-z0-9_]*$/);
/** Common configuration plus optional fields translated only by supporting Providers. */
export const McpServerConfigSchema = z
  .discriminatedUnion('type', [
    z
      .object({
        type: z.literal('stdio'),
        command: z.string().trim().min(1).max(4096),
        args: z.array(z.string().max(16384)).max(128).default([]),
        env: values.optional(),
        envVars: z
          .array(environmentName)
          .max(128)
          .refine((names) => new Set(names).size === names.length)
          .optional(),
        cwd: z.string().trim().min(1).max(4096).optional(),
      })
      .strict(),
    z
      .object({
        type: z.literal('http'),
        url: z.url().refine((value) => ['http:', 'https:'].includes(new URL(value).protocol)),
        headers: values.optional(),
        bearerTokenEnvVar: environmentName.optional(),
        envHeaders: z.record(z.string().min(1), environmentName).optional(),
      })
      .strict(),
  ])
  .superRefine((config, ctx) => {
    if (config.type === 'stdio') {
      if (config.envVars?.some((name) => Object.hasOwn(config.env ?? {}, name)))
        ctx.addIssue({
          code: 'custom',
          message: 'Environment names must not appear in both env and envVars.',
        });
      return;
    }
    const names = [
      ...Object.keys(config.headers ?? {}),
      ...Object.keys(config.envHeaders ?? {}),
      ...(config.bearerTokenEnvVar ? ['Authorization'] : []),
    ].map((name) => name.toLowerCase());
    if (new Set(names).size !== names.length)
      ctx.addIssue({
        code: 'custom',
        message: 'HTTP header names must be unique across credential sources.',
      });
  });
export type McpServerConfig = z.infer<typeof McpServerConfigSchema>;

/** Serialize references without reading environment values; the provider resolves them at connection time. */
export function nativeMcpHeaders(
  config: Extract<McpServerConfig, { type: 'http' }>,
  kind: ProviderKind,
): Record<string, string> {
  const reference = (name: string) => (kind === 'opencode' ? `{env:${name}}` : '${' + name + '}');
  return {
    ...config.headers,
    ...Object.fromEntries(
      Object.entries(config.envHeaders ?? {}).map(([name, variable]) => [
        name,
        reference(variable),
      ]),
    ),
    ...(config.bearerTokenEnvVar
      ? { Authorization: `Bearer ${reference(config.bearerTokenEnvVar)}` }
      : {}),
  };
}
/** Only exact supported references are promoted; compound expressions remain ordinary header values. */
export function portableMcpHeaders(headers: Record<string, string>, kind?: ProviderKind) {
  const literal: Record<string, string> = {};
  const envHeaders: Record<string, string> = {};
  let bearerTokenEnvVar: string | undefined;
  const reference = (value: string) => {
    const dollar = value.match(/^\$\{([A-Za-z_][A-Za-z0-9_]*)\}$/)?.[1];
    const openCode = value.match(/^\{env:([A-Za-z_][A-Za-z0-9_]*)\}$/)?.[1];
    return kind === 'opencode'
      ? openCode
      : kind === 'codex'
        ? undefined
        : kind
          ? dollar
          : (dollar ?? openCode);
  };
  for (const [name, value] of Object.entries(headers)) {
    const bearer =
      name.toLowerCase() === 'authorization' && value.startsWith('Bearer ')
        ? reference(value.slice(7))
        : undefined;
    const variable = reference(value);
    if (bearer) bearerTokenEnvVar = bearer;
    else if (variable) envHeaders[name] = variable;
    else literal[name] = value;
  }
  return {
    ...(Object.keys(literal).length ? { headers: literal } : {}),
    ...(Object.keys(envHeaders).length ? { envHeaders } : {}),
    ...(bearerTokenEnvVar ? { bearerTokenEnvVar } : {}),
  };
}

/** Reject unsupported fields before writing, rather than silently losing configuration. */
export function unsupportedMcpFields(config: McpServerConfig, kind: ProviderKind): string[] {
  if (kind === 'codex') return [];
  if (config.type === 'stdio')
    return [
      ...(config.envVars !== undefined ? ['envVars'] : []),
      ...(config.cwd && kind !== 'pi' ? ['cwd'] : []),
    ];
  return [];
}
export const McpOAuthClientSchema = z
  .object({
    clientId: z.string().trim().min(1).max(4096),
    clientSecret: z.string().max(16384).optional(),
    scope: z.string().max(4096).optional(),
  })
  .strict();
export type McpOAuthClient = z.infer<typeof McpOAuthClientSchema>;
export const McpAddInputSchema = z
  .object({
    providerInstanceId: ProviderInstanceIdSchema,
    name: z.string().regex(/^[A-Za-z0-9_][A-Za-z0-9_-]{0,127}$/),
    config: McpServerConfigSchema,
    groupId: z.uuid().optional(),
    associationOnly: z.boolean().optional(),
    // Export retries accept identical native entries without overwriting user configuration.
    allowExisting: z.boolean().optional(),
    management: z.enum(['native', 'hearth']).optional(),
    oauthClient: McpOAuthClientSchema.optional(),
  })
  .strict();
export type McpAddInput = z.infer<typeof McpAddInputSchema>;
export const McpListInputSchema = z.object({ providerInstanceId: ProviderInstanceIdSchema });
export const McpSetEnabledInputSchema = z
  .object({
    providerInstanceId: ProviderInstanceIdSchema,
    name: z.string().min(1).max(256),
    enabled: z.boolean(),
  })
  .strict();
export type McpSetEnabledInput = z.infer<typeof McpSetEnabledInputSchema>;
export const McpAuthStateSchema = z.enum([
  'unauthorized',
  'authorizing',
  'authorized',
  'configured',
  'required',
  'client_required',
  'failed',
]);
export type McpAuthState = z.infer<typeof McpAuthStateSchema>;
export const McpAuthorizeInputSchema = z
  .object({ managedId: z.uuid(), action: z.enum(['start', 'cancel', 'revoke']) })
  .strict();
export const McpAuthorizeResultSchema = z.object({
  name: z.string().optional(),
  managedId: z.uuid(),
  state: McpAuthStateSchema,
});

/** Inventory deliberately excludes credentials and connection status. */
export const McpInventorySchema = z.object({
  providerInstanceId: ProviderInstanceIdSchema,
  target: z.string(),
  canToggle: z.boolean().optional(),
  nativeError: z.string().optional(),
  associationError: z.boolean().optional(),
  servers: z.array(
    z.object({
      name: z.string(),
      transport: z.enum(['stdio', 'http', 'sse', 'unknown']),
      endpoint: z.string(),
      enabled: z.boolean(),
      groupId: z.uuid().optional(),
      syncPending: z.boolean().optional(),
      managedId: z.uuid().optional(),
      authState: McpAuthStateSchema.optional(),
    }),
  ),
});
export type McpInventory = z.infer<typeof McpInventorySchema>;

export const McpEditReadInputSchema = z
  .object({ providerInstanceId: ProviderInstanceIdSchema, name: z.string().min(1).max(256) })
  .strict();
export type McpEditReadInput = z.infer<typeof McpEditReadInputSchema>;
export const McpEditMemberSchema = z.object({
  providerInstanceId: ProviderInstanceIdSchema,
  name: z.string(),
  target: z.string(),
  displayName: z.string(),
  kind: z.enum(['codex', 'claude', 'opencode', 'pi']),
  revision: z.string().optional(),
  error: z.string().optional(),
  status: z.enum(['pending', 'saved', 'failed']).default('pending'),
});
/** Secrets are returned only to the explicit editor, never in inventory. */
export const McpEditSnapshotSchema = z.object({
  editId: z.uuid(),
  managedId: z.uuid().optional(),
  authState: McpAuthStateSchema.optional(),
  oauthClient: McpOAuthClientSchema.optional(),
  name: z.string(),
  groupId: z.uuid().optional(),
  config: McpServerConfigSchema.optional(),
  readOnlyDetails: z.string().optional(),
  members: z.array(McpEditMemberSchema),
  operationId: z.uuid().optional(),
});
export type McpEditSnapshot = z.infer<typeof McpEditSnapshotSchema>;
export const McpEditUpdateInputSchema = z
  .object({
    editId: z.uuid(),
    config: McpServerConfigSchema,
    oauthClient: McpOAuthClientSchema.optional(),
  })
  .strict();
export type McpEditUpdateInput = z.infer<typeof McpEditUpdateInputSchema>;
export const McpEditRetryInputSchema = z.object({ operationId: z.uuid() }).strict();
export const McpEditResultSchema = z.object({
  operationId: z.uuid(),
  complete: z.boolean(),
  pending: z.boolean().optional(),
  members: z.array(McpEditMemberSchema),
  inventories: z.array(McpInventorySchema),
});
export type McpEditResult = z.infer<typeof McpEditResultSchema>;

/** Imports one portable or OpenCode entry, rejecting fields we cannot preserve. */
export function parseMcpImport(
  json: string,
  fallbackName: string,
): { name: string; config: McpServerConfig } {
  const parsed: unknown = JSON.parse(json);
  const object = z.record(z.string(), z.unknown()).parse(parsed);
  let name = fallbackName;
  let entry = object;
  const wrapper = object.mcpServers ?? object.mcp ?? object.mcp_servers;
  if (wrapper !== undefined) {
    if (Object.keys(object).length !== 1) throw new Error('MCP_IMPORT_FIELDS');
    const entries = Object.entries(z.record(z.string(), z.unknown()).parse(wrapper));
    if (entries.length !== 1) throw new Error('MCP_IMPORT_SINGLE');
    name = entries[0]![0];
    entry = z.record(z.string(), z.unknown()).parse(entries[0]![1]);
  }
  const codexHeaders = Object.hasOwn(entry, 'http_headers');
  // Codex's native names are accepted without resolving environment values during import.
  for (const [native, portable] of Object.entries({
    env_vars: 'envVars',
    http_headers: 'headers',
    env_http_headers: 'envHeaders',
    bearer_token_env_var: 'bearerTokenEnvVar',
  })) {
    if (Object.hasOwn(entry, native)) {
      if (Object.hasOwn(entry, portable)) throw new Error('MCP_IMPORT_FIELDS');
      entry = { ...entry, [portable]: entry[native] };
      delete entry[native];
    }
  }
  if (entry.type === 'local') {
    const native = z
      .object({
        type: z.literal('local'),
        command: z.array(z.string()).min(1),
        environment: values.optional(),
      })
      .strict()
      .parse(entry);
    entry = {
      type: 'stdio',
      command: native.command[0],
      args: native.command.slice(1),
      ...(native.environment ? { env: native.environment } : {}),
    };
  } else if (entry.type === 'remote') {
    const native = z
      .object({ type: z.literal('remote'), url: z.string(), headers: values.optional() })
      .strict()
      .parse(entry);
    entry = { ...native, type: 'http' };
  } else if (entry.type === undefined) {
    entry = { ...entry, type: entry.url !== undefined ? 'http' : 'stdio' };
  } else if (entry.type === 'streamable-http') entry = { ...entry, type: 'http' };
  if (entry.type === 'http' && entry.headers && !codexHeaders) {
    McpServerConfigSchema.parse(entry);
    const headers = values.parse(entry.headers);
    const portable = portableMcpHeaders(headers);
    entry = {
      ...entry,
      headers: undefined,
      ...portable,
      ...(entry.envHeaders
        ? { envHeaders: { ...portable.envHeaders, ...values.parse(entry.envHeaders) } }
        : {}),
      ...(entry.bearerTokenEnvVar ? { bearerTokenEnvVar: entry.bearerTokenEnvVar } : {}),
    };
  }
  return { name, config: McpServerConfigSchema.parse(entry) };
}

export const McpRemoveInputSchema = z.object({ editId: z.uuid() }).strict();
export type McpRemoveInput = z.infer<typeof McpRemoveInputSchema>;

/** Idempotent release of transient editor state; persisted partial operations remain retryable. */
export const McpEditReleaseInputSchema = z.object({ editId: z.uuid() }).strict();
