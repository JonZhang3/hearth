import { z } from 'zod';
import { WorkspaceIdSchema } from './workspace.ts';

export const GitHubRepositoryNameSchema = z
  .string()
  .regex(/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/)
  .max(256)
  .refine((value) => value.split('/').every((part) => part !== '.' && part !== '..'));
export const GitHubRepositorySchema = z.object({
  id: z.number().int(),
  fullName: GitHubRepositoryNameSchema,
  defaultBranch: z.string(),
  fork: z.boolean(),
  parent: GitHubRepositoryNameSchema.nullable(),
  source: GitHubRepositoryNameSchema.nullable(),
  canPush: z.boolean(),
  private: z.boolean(),
});
export type GitHubRepository = z.infer<typeof GitHubRepositorySchema>;
/** Native integrations have connection state, independent of bundled Skill policy. */
export const NativeIntegrationSchema = z.object({
  id: z.literal('github'),
  kind: z.literal('native'),
});
export const GitHubConnectionSchema = NativeIntegrationSchema.extend({
  configured: z.boolean(),
  enabled: z.boolean(),
  login: z.string().nullable(),
  avatarUrl: z.string().url().nullable().optional(),
  email: z.string().nullable().optional(),
  expiresAt: z.number().nullable(),
  connectedAt: z.number().nullable().optional(),
  installationUrl: z.string().nullable(),
});
export const GitHubItemSchema = z.object({
  id: z.number().int(),
  number: z.number().int().positive(),
  repository: GitHubRepositoryNameSchema,
  title: z.string(),
  body: z.string(),
  url: z.string().url(),
  state: z.string(),
  author: z.string(),
  updatedAt: z.string(),
  labels: z.array(z.string()),
  draft: z.boolean(),
  kind: z.enum(['issue', 'pr']),
});
export type GitHubItem = z.infer<typeof GitHubItemSchema>;
export const GitHubMappingSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  repository: GitHubRepositorySchema,
  target: GitHubRepositoryNameSchema,
  pushRepository: GitHubRepositoryNameSchema.nullable(),
});
export type GitHubMapping = z.infer<typeof GitHubMappingSchema>;
export const GitHubCommandSchema = z.discriminatedUnion('action', [
  z.object({ action: z.literal('status') }),
  z.object({ action: z.literal('profile') }),
  z.object({ action: z.literal('refresh') }),
  z.object({ action: z.literal('enable'), enabled: z.boolean() }),
  z.object({ action: z.literal('authorize') }),
  z.object({ action: z.literal('cancel') }),
  z.object({ action: z.literal('poll'), sessionId: z.string().uuid() }),
  z.object({ action: z.literal('disconnect') }),
  z.object({
    action: z.literal('discover'),
    workspaceId: WorkspaceIdSchema,
    repository: GitHubRepositoryNameSchema.optional(),
  }),
  z.object({
    action: z.literal('mapping'),
    workspaceId: WorkspaceIdSchema,
    target: GitHubRepositoryNameSchema,
    pushRepository: GitHubRepositoryNameSchema.nullable(),
  }),
  z.object({
    action: z.literal('search'),
    workspaceIds: z.array(WorkspaceIdSchema).min(1).max(100),
    scope: z.enum(['target', 'development']),
    kind: z.enum(['issue', 'pr']),
    query: z.string().max(1024),
    page: z.number().int().min(1).max(10),
  }),
  z.object({
    action: z.literal('detail'),
    repository: GitHubRepositoryNameSchema,
    number: z.number().int().positive(),
    kind: z.enum(['issue', 'pr']),
  }),
  z.object({
    action: z.literal('createIssue'),
    repository: GitHubRepositoryNameSchema,
    title: z.string().trim().min(1).max(256),
    body: z.string().max(60000),
    labels: z.array(z.string().min(1).max(100)).max(20).optional(),
    assignees: z
      .array(z.string().regex(/^[A-Za-z0-9-]+$/))
      .max(10)
      .optional(),
  }),
  z.object({ action: z.literal('forks'), workspaceId: WorkspaceIdSchema }),
  z.object({ action: z.literal('link'), workspaceId: WorkspaceIdSchema, item: GitHubItemSchema }),
  z.object({ action: z.literal('links'), workspaceId: WorkspaceIdSchema }),
  z.object({ action: z.literal('preparePull'), workspaceId: WorkspaceIdSchema }),
  z.object({
    action: z.literal('createPull'),
    workspaceId: WorkspaceIdSchema,
    expectedBranch: z.string().min(1).max(256),
    expectedHead: z.string().nullable(),
    base: z.string().min(1).max(256),
    title: z.string().trim().min(1).max(256),
    body: z.string().max(60000),
    draft: z.boolean(),
    push: z.boolean(),
  }),
]);
export type GitHubCommand = z.infer<typeof GitHubCommandSchema>;
export const GitHubResultSchema = z.object({
  connection: GitHubConnectionSchema.optional(),
  authorization: z
    .object({
      sessionId: z.string(),
      userCode: z.string(),
      verificationUrl: z.string(),
      expiresAt: z.number(),
      interval: z.number(),
    })
    .optional(),
  pending: z.boolean().optional(),
  mapping: GitHubMappingSchema.optional(),
  candidates: z.array(GitHubRepositoryNameSchema).optional(),
  repositories: z.array(GitHubRepositorySchema).optional(),
  items: z.array(GitHubItemSchema).optional(),
  item: GitHubItemSchema.optional(),
  total: z.number().optional(),
  incomplete: z.boolean().optional(),
  unavailableRepositories: z.array(z.string()).optional(),
  comments: z
    .array(z.object({ author: z.string(), body: z.string(), state: z.string().optional() }))
    .optional(),
  files: z
    .array(
      z.object({
        path: z.string(),
        status: z.string(),
        patch: z.string().optional(),
        additions: z.number(),
        deletions: z.number(),
      }),
    )
    .optional(),
  checks: z
    .array(z.object({ name: z.string(), state: z.string(), url: z.string().nullable() }))
    .optional(),
  pull: z
    .object({
      head: z.string().nullable(),
      headSha: z.string().nullable(),
      base: z.string(),
      target: GitHubRepositoryNameSchema,
      pushRepository: GitHubRepositoryNameSchema,
      dirty: z.boolean(),
      ahead: z.number(),
    })
    .optional(),
});
export type GitHubResult = z.infer<typeof GitHubResultSchema>;
