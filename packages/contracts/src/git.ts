import { z } from 'zod';

import { FileDiskBaselineSchema } from './file-baseline.ts';
import { FileRelativePathSchema } from './files.ts';
import { WorkspaceIdSchema } from './workspace.ts';
import { TurnIdSchema, ThreadIdSchema } from './provider.ts';

export const GitRefSchema = z
  .string()
  .min(1)
  .max(1024)
  .refine((value) => value === value.trim() && !value.startsWith('-') && !value.includes('\0'), {
    message: 'Git ref must be a safe, non-option value.',
  });
export type GitRef = z.infer<typeof GitRefSchema>;

export const GitRemoteNameSchema = z
  .string()
  .min(1)
  .max(255)
  .refine((value) => value === value.trim() && !value.startsWith('-') && !value.includes('\0'), {
    message: 'Git remote name must be a safe, non-option value.',
  });

export const GitFileAreaSchema = z.enum([
  'conflict',
  'committed',
  'staged',
  'unstaged',
  'untracked',
]);
export type GitFileArea = z.infer<typeof GitFileAreaSchema>;

export const GitFileStatusSchema = z.enum([
  'added',
  'modified',
  'deleted',
  'renamed',
  'copied',
  'type-changed',
  'unmerged',
  'unknown',
]);
export type GitFileStatus = z.infer<typeof GitFileStatusSchema>;

export const GitFileChangeSchema = z.object({
  path: FileRelativePathSchema,
  previousPath: FileRelativePathSchema.optional(),
  area: GitFileAreaSchema,
  status: GitFileStatusSchema,
  additions: z.number().int().nonnegative().optional(),
  deletions: z.number().int().nonnegative().optional(),
});
export type GitFileChange = z.infer<typeof GitFileChangeSchema>;

export const GitDecorationEntrySchema = GitFileChangeSchema.omit({
  additions: true,
  deletions: true,
});
export type GitDecorationEntry = z.infer<typeof GitDecorationEntrySchema>;

export const GitDecorationResultSchema = z.object({
  entries: z.array(GitDecorationEntrySchema).max(1_000),
  didHitLimit: z.boolean(),
});
export type GitDecorationResult = z.infer<typeof GitDecorationResultSchema>;

export const GitOperationStateSchema = z.enum([
  'none',
  'merge',
  'rebase',
  'cherry-pick',
  'revert',
  'unknown',
]);
export type GitOperationState = z.infer<typeof GitOperationStateSchema>;

export const GitStatusResultSchema = z.object({
  branch: z.string().max(1024).nullable(),
  head: z.string().max(128).nullable(),
  upstream: z.string().max(1024).nullable(),
  ahead: z.number().int().nonnegative(),
  behind: z.number().int().nonnegative(),
  operation: GitOperationStateSchema,
  entries: z.array(GitFileChangeSchema),
});
export type GitStatusResult = z.infer<typeof GitStatusResultSchema>;

export const GitCompareInputSchema = z
  .object({
    workspaceId: WorkspaceIdSchema,
    target: GitRefSchema,
  })
  .strict();
export type GitCompareInput = z.infer<typeof GitCompareInputSchema>;

export const GitCompareResultSchema = z.object({
  target: GitRefSchema,
  targetHead: z.string().min(1).max(128),
  mergeBase: z.string().nullable(),
  ahead: z.number().int().nonnegative(),
  behind: z.number().int().nonnegative(),
  // Missing aggregate statistics mean that the Runtime could not produce a complete bounded total.
  lineStats: z
    .object({
      additions: z.number().int().nonnegative(),
      deletions: z.number().int().nonnegative(),
    })
    .optional(),
  entries: z.array(GitFileChangeSchema),
});
export type GitCompareResult = z.infer<typeof GitCompareResultSchema>;

// Repository notifications include changes from another worktree and must bypass local mutation deduplication.
export const GitChangedOriginSchema = z.enum(['watch', 'mutation', 'repository', 'lifecycle']);
export type GitChangedOrigin = z.infer<typeof GitChangedOriginSchema>;

export const GitChangedEventSchema = z.object({
  eventId: z.string().min(1),
  type: z.literal('git.changed'),
  createdAt: z.string().datetime(),
  workspaceId: WorkspaceIdSchema,
  origin: GitChangedOriginSchema,
});
export type GitChangedEvent = z.infer<typeof GitChangedEventSchema>;

export const GitHistoryRefSchema = z.object({
  fullName: z.string().min(1).max(1_100),
  name: z.string().min(1).max(1_024),
  kind: z.enum(['local', 'remote', 'tag']),
  isHead: z.boolean(),
});
export type GitHistoryRef = z.infer<typeof GitHistoryRefSchema>;

export const GitHistoryReferenceSchema = GitHistoryRefSchema.omit({ isHead: true }).extend({
  revision: z.string().min(1).max(128),
});
export type GitHistoryReference = z.infer<typeof GitHistoryReferenceSchema>;

export const GitHistorySelectionSchema = z.discriminatedUnion('mode', [
  z.object({ mode: z.literal('comparison'), target: GitRefSchema.nullable() }),
  z.object({ mode: z.literal('auto') }),
  z.object({ mode: z.literal('all') }),
  z.object({ mode: z.literal('custom'), refs: z.array(GitRefSchema).min(1).max(100) }),
]);
export type GitHistorySelection = z.infer<typeof GitHistorySelectionSchema>;

export const GitHistoryFilterSchema = z
  .object({
    query: z.string().trim().max(256).default(''),
    authorEmails: z.array(z.string().min(1).max(320)).max(20).default([]),
    after: z.string().datetime({ offset: true }).optional(),
    before: z.string().datetime({ offset: true }).optional(),
  })
  .refine(
    (value) => !value.after || !value.before || Date.parse(value.after) < Date.parse(value.before),
    { message: 'History start time must be earlier than the end time.', path: ['before'] },
  );
export type GitHistoryFilter = z.infer<typeof GitHistoryFilterSchema>;

export const GitHistoryScopeSchema = z.object({
  mode: z.enum(['comparison', 'auto', 'all', 'custom']),
  current: GitHistoryReferenceSchema.nullable(),
  upstream: GitHistoryReferenceSchema.nullable(),
  base: GitHistoryReferenceSchema.nullable(),
  comparison: GitHistoryReferenceSchema.nullable(),
  heads: z.array(GitHistoryReferenceSchema).max(100),
  refsDigest: z.string().max(128).nullable(),
});
export type GitHistoryScope = z.infer<typeof GitHistoryScopeSchema>;

export const GitHistoryContextSchema = z.object({
  scope: GitHistoryScopeSchema,
  refs: z.array(GitHistoryReferenceSchema).max(20_000),
  divergence: z
    .object({
      ref: GitHistoryReferenceSchema,
      mergeBase: z.string().min(1).max(128).nullable(),
      ahead: z.number().int().nonnegative(),
      behind: z.number().int().nonnegative(),
    })
    .nullable(),
});
export type GitHistoryContext = z.infer<typeof GitHistoryContextSchema>;

export const GitHistoryContextInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  selection: GitHistorySelectionSchema,
});

export const GitHistoryInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  scope: GitHistoryScopeSchema,
  filter: GitHistoryFilterSchema.default({ query: '', authorEmails: [] }),
  cursor: z.string().max(2_048).optional(),
});
export type GitHistoryInput = z.infer<typeof GitHistoryInputSchema>;

export const GitHistoryItemSchema = z.object({
  id: z.string().min(1).max(128),
  parentIds: z.array(z.string().min(1).max(128)).max(100),
  // Existing repositories may contain messages beyond Hearth's commit input limit.
  // History remains bounded by the page size and the Runtime Git output limit.
  subject: z.string(),
  message: z.string(),
  author: z.string().max(1_000),
  authorEmail: z.string().max(1_000),
  authoredAt: z.string().datetime({ offset: true }),
  committedAt: z.string().datetime({ offset: true }),
  refs: z.array(GitHistoryRefSchema).max(100),
});
export type GitHistoryItem = z.infer<typeof GitHistoryItemSchema>;

export const GitHistoryPageSchema = z.object({
  snapshotScope: GitHistoryScopeSchema,
  items: z.array(GitHistoryItemSchema).max(50),
  nextCursor: z.string().nullable(),
});
export type GitHistoryPage = z.infer<typeof GitHistoryPageSchema>;

export const GitHistoryAuthorSchema = z.object({
  name: z.string().max(1_000),
  email: z.string().max(1_000),
  commitCount: z.number().int().nonnegative(),
});
export type GitHistoryAuthor = z.infer<typeof GitHistoryAuthorSchema>;

export const GitHistoryAuthorsResultSchema = z.object({
  snapshotScope: GitHistoryScopeSchema,
  authors: z.array(GitHistoryAuthorSchema).max(1_000),
  didHitLimit: z.boolean(),
});
export type GitHistoryAuthorsResult = z.infer<typeof GitHistoryAuthorsResultSchema>;

export const GitHistoryCountResultSchema = z.object({
  snapshotScope: GitHistoryScopeSchema,
  count: z.number().int().nonnegative(),
});
export type GitHistoryCountResult = z.infer<typeof GitHistoryCountResultSchema>;

export const GitBranchSchema = z.object({
  name: z.string().min(1).max(1024),
  fullName: z.string().min(1).max(1100),
  kind: z.enum(['local', 'remote']),
  current: z.boolean(),
  target: z.string().max(128).nullable(),
  upstream: z.string().max(1024).nullable(),
  ahead: z.number().int().nonnegative().nullable(),
  behind: z.number().int().nonnegative().nullable(),
  subject: z.string().max(100_000),
  checkedOutWorkspaceId: WorkspaceIdSchema.nullable(),
});
export type GitBranch = z.infer<typeof GitBranchSchema>;

/** Requests cheap branch metadata independently from optional graph traversal. */
export const GitBranchesInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  includeDivergence: z.boolean().default(true),
});

/** Bounds branch detail work and accepts only canonical branch namespaces. */
export const GitBranchDivergenceInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  refs: z
    .array(
      GitRefSchema.refine(
        (ref) => ref.startsWith('refs/heads/') || ref.startsWith('refs/remotes/'),
      ),
    )
    .max(64),
});
export type GitBranchDivergenceInput = z.infer<typeof GitBranchDivergenceInputSchema>;

/** Pins divergence counts to immutable branch and upstream revisions. */
export const GitBranchDivergenceSchema = z.object({
  fullName: GitRefSchema,
  target: z.string().nullable(),
  upstreamTarget: z.string().nullable(),
  ahead: z.number().int().nonnegative().nullable(),
  behind: z.number().int().nonnegative().nullable(),
  unavailable: z.boolean(),
});
export type GitBranchDivergence = z.infer<typeof GitBranchDivergenceSchema>;

export const GitRemoteSchema = z.object({
  name: GitRemoteNameSchema,
  fetchUrl: z.string().max(4096),
  pushUrl: z.string().max(4096),
  headBranch: z.string().max(1024).nullable(),
  branches: z.array(z.string().min(1).max(1024)).max(20_000),
});
export type GitRemote = z.infer<typeof GitRemoteSchema>;

export const GitDiffSourceSchema = z.discriminatedUnion('kind', [
  z.object({
    kind: z.literal('status'),
    area: z.enum(['conflict', 'staged', 'unstaged', 'untracked']),
    path: FileRelativePathSchema,
    previousPath: FileRelativePathSchema.optional(),
  }),
  z.object({
    kind: z.literal('committed'),
    target: GitRefSchema,
    path: FileRelativePathSchema,
    previousPath: FileRelativePathSchema.optional(),
  }),
  z.object({
    kind: z.literal('commit'),
    commit: GitRefSchema,
    path: FileRelativePathSchema,
    previousPath: FileRelativePathSchema.optional(),
  }),
  z.object({
    kind: z.literal('chat-activity'),
    threadId: ThreadIdSchema,
    activityId: z.string().min(1),
    turnId: TurnIdSchema.optional(),
    path: FileRelativePathSchema,
    previousPath: FileRelativePathSchema.optional(),
  }),
]);
export type GitDiffSource = z.infer<typeof GitDiffSourceSchema>;

export const GitDiffResultSchema = z.object({
  path: FileRelativePathSchema,
  original: z.string().optional(),
  modified: z.string().optional(),
  patch: z.string().optional(),
  modifiedBaseline: FileDiskBaselineSchema.optional(),
  state: z.enum(['text', 'patch', 'binary', 'too-large', 'missing']),
});
export type GitDiffResult = z.infer<typeof GitDiffResultSchema>;

export const GitChangeInputSchema = z.discriminatedUnion('action', [
  z
    .object({
      workspaceId: WorkspaceIdSchema,
      action: z.literal('stage-all'),
    })
    .strict(),
  z
    .object({
      workspaceId: WorkspaceIdSchema,
      action: z.enum(['stage', 'unstage', 'discard']),
      paths: z.array(FileRelativePathSchema).min(1).max(1_000),
      area: GitFileAreaSchema.optional(),
    })
    .strict(),
]);
export type GitChangeInput = z.infer<typeof GitChangeInputSchema>;

export const GitCommitInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  message: z.string().trim().min(1).max(100_000),
  all: z.boolean().default(false),
  amend: z.boolean().default(false),
  signoff: z.boolean().default(false),
});
export type GitCommitInput = z.infer<typeof GitCommitInputSchema>;

export const GitTagCreateInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  name: GitRefSchema,
  commit: GitRefSchema,
  message: z.string().trim().min(1).max(100_000).optional(),
});
export type GitTagCreateInput = z.infer<typeof GitTagCreateInputSchema>;

export const GitBranchActionInputSchema = z.discriminatedUnion('action', [
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('set-upstream'),
    branch: GitRefSchema,
    upstream: GitRefSchema,
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('unset-upstream'),
    branch: GitRefSchema,
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('checkout-tracking'),
    branch: GitRefSchema,
    upstream: GitRefSchema,
  }),
  z.object({ workspaceId: WorkspaceIdSchema, action: z.literal('switch'), branch: GitRefSchema }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('create'),
    branch: GitRefSchema,
    startPoint: GitRefSchema,
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('rename'),
    branch: GitRefSchema,
    newName: GitRefSchema,
  }),
  z.object({ workspaceId: WorkspaceIdSchema, action: z.literal('delete'), branch: GitRefSchema }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.enum(['merge', 'rebase']),
    branch: GitRefSchema,
  }),
]);
export type GitBranchActionInput = z.infer<typeof GitBranchActionInputSchema>;

export const GitRecoveryInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  action: z.enum(['continue', 'abort']),
  operation: z.enum(['merge', 'rebase', 'cherry-pick', 'revert']),
});
export type GitRecoveryInput = z.infer<typeof GitRecoveryInputSchema>;

/** URLs remain opaque Git addresses; reject option injection and line/control delimiters. */
export const GitRemoteUrlSchema = z
  .string()
  .trim()
  .min(1)
  .max(4096)
  .refine((value) => !value.startsWith('-') && !/[\x00-\x1f\x7f]/.test(value));

export const GitRemoteActionInputSchema = z.discriminatedUnion('action', [
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.enum(['fetch', 'pull', 'fast-forward', 'push', 'force-push', 'sync', 'publish']),
    remote: GitRemoteNameSchema.optional(),
    branch: GitRefSchema.optional(),
  }),
  z.object({ workspaceId: WorkspaceIdSchema, action: z.literal('fetch-all') }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('add'),
    remote: GitRemoteNameSchema,
    url: GitRemoteUrlSchema,
    fetch: z.boolean(),
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('edit'),
    remote: GitRemoteNameSchema,
    url: GitRemoteUrlSchema.optional(),
    pushUrl: GitRemoteUrlSchema.nullable().optional(),
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('rename'),
    remote: GitRemoteNameSchema,
    newName: GitRemoteNameSchema,
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('remove'),
    remote: GitRemoteNameSchema,
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('delete-branch'),
    remote: GitRemoteNameSchema,
    branch: GitRefSchema,
  }),
  z.object({
    workspaceId: WorkspaceIdSchema,
    action: z.literal('push-to'),
    remote: GitRemoteNameSchema,
    branch: GitRefSchema,
    setUpstream: z.boolean(),
    // Pin publishing to the source the user reviewed, even if HEAD changes before Git runs.
    expectedSource: z
      .object({ branch: GitRefSchema, head: z.string().regex(/^[a-f0-9]{40,64}$/i) })
      .optional(),
  }),
]);
export type GitRemoteActionInput = z.infer<typeof GitRemoteActionInputSchema>;

/** Exact ref aliases captured before a remote rename or removal. */
export const GitRefChangeSchema = z.object({ from: GitRefSchema, to: GitRefSchema.nullable() });
export type GitRefChange = z.infer<typeof GitRefChangeSchema>;

/** Best-effort facts captured inside the Git mutation, never inferred from Renderer caches. */
export const GitRemoteSummarySchema = z.object({
  action: z.enum(['fetch', 'fetch-all', 'pull', 'fast-forward', 'sync']),
  branch: z.string().optional(),
  upstream: z.string().optional(),
  pulled: z.number().int().nonnegative().optional(),
  pushed: z.number().int().nonnegative().optional(),
  changed: z.boolean().optional(),
  completed: z.boolean().optional(),
  newCommits: z.number().int().nonnegative().optional(),
  updatedBranches: z.number().int().nonnegative().optional(),
  addedBranches: z.number().int().nonnegative().optional(),
  removedBranches: z.number().int().nonnegative().optional(),
  forcedBranches: z.number().int().nonnegative().optional(),
  changedTags: z.number().int().nonnegative().optional(),
  remotes: z.array(z.object({ remote: z.string(), error: z.string().optional() })).optional(),
  failedPhase: z.enum(['fetch', 'pull', 'push']).optional(),
  conflicts: z.number().int().nonnegative().optional(),
});
export type GitRemoteSummary = z.infer<typeof GitRemoteSummarySchema>;

export const GitMutationResultSchema = z.object({
  remoteSummary: GitRemoteSummarySchema.optional(),
  status: GitStatusResultSchema,
  remoteChange: z
    .object({
      workspaceIds: z.array(WorkspaceIdSchema),
      remote: GitRemoteNameSchema,
      newName: GitRemoteNameSchema.nullable(),
      refs: z.array(GitRefChangeSchema),
    })
    .optional(),
  remoteResults: z
    .array(z.object({ remote: GitRemoteNameSchema, error: z.string().optional() }))
    .optional(),
});
export type GitMutationResult = z.infer<typeof GitMutationResultSchema>;

/** IPC envelope preserves partial results while the ordinary remote API continues to reject failures. */
export type GitRemoteNotificationResult =
  | { ok: true; result: GitMutationResult }
  | { ok: false; message: string; summary?: GitRemoteSummary };

/** Historical summaries never include file contents. */
export const TurnChangesInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema,
  turnIds: z.array(TurnIdSchema).min(1).max(100),
});
export const TurnChangesResultSchema = z.array(
  z.object({
    turnId: TurnIdSchema,
    state: z.enum(['ready', 'partial', 'unavailable']),
    phase: z.enum(['collecting', 'finalizing', 'settled']).optional(),
    source: z.enum(['snapshot', 'evidence']).optional(),
    reasons: z.array(z.string()).optional(),
    overlap: z.boolean().optional(),
    revision: z.number().int().nonnegative().optional(),
    files: z.array(
      z.object({
        path: FileRelativePathSchema,
        state: z.enum(['text', 'patch', 'missing']),
        additions: z.number().int().nonnegative().optional(),
        deletions: z.number().int().nonnegative().optional(),
      }),
    ),
  }),
);
export type TurnChangesInput = z.infer<typeof TurnChangesInputSchema>;
export type TurnChangesResult = z.infer<typeof TurnChangesResultSchema>;

export const GitExportPatchInputSchema = z
  .object({
    workspaceId: WorkspaceIdSchema,
    source: GitDiffSourceSchema,
    collection: z.enum(['uncommitted', 'commit', 'turn']).optional(),
  })
  .strict();
export type GitExportPatchInput = z.infer<typeof GitExportPatchInputSchema>;
export const GitExportPatchResultSchema = z.discriminatedUnion('state', [
  z.object({ state: z.literal('ready'), patch: z.string().max(6_000_000) }),
  z.object({
    state: z.literal('unavailable'),
    reason: z.enum(['conflict', 'tooLarge', 'historical', 'empty', 'failed']),
  }),
]);
export type GitExportPatchResult = z.infer<typeof GitExportPatchResultSchema>;
