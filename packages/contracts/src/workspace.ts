import { TurnIdSchema } from './provider.ts';
import { z } from 'zod';
import { ExecutionHostSchema, ProjectHostBindingIdSchema } from './execution-host.ts';
import { FileDiskBaselineSchema } from './file-baseline.ts';
import { TerminalPaneIdSchema, TerminalTabIdSchema, TerminalTabSchema } from './terminal.ts';
import { ProviderInstanceIdSchema, ThreadIdSchema } from './provider.ts';

export const ProjectIdSchema = z.string().min(1).brand<'ProjectId'>();
export type ProjectId = z.infer<typeof ProjectIdSchema>;

export const WorkspaceIdSchema = z.string().min(1).brand<'WorkspaceId'>();
export type WorkspaceId = z.infer<typeof WorkspaceIdSchema>;

export const ProjectVcsSchema = z.enum(['git', 'none']);
export type ProjectVcs = z.infer<typeof ProjectVcsSchema>;

export const ProjectDisplayNameSchema = z.string().trim().min(1).max(160);
export const WorkspaceDisplayNameSchema = z.string().trim().min(1).max(160);

export const ProjectIconNameSchema = z.enum([
  'folder',
  'money',
  'book',
  'education',
  'edit',
  'design',
  'code',
  'terminal',
  'music',
  'entertainment',
  'brush',
  'palette',
  'health',
  'settings',
  'flower',
  'briefcase',
  'analytics',
  'award',
  'fitness',
  'notebook',
  'legal',
  'global',
  'travel',
  'tools',
  'pet',
  'science',
  'brain',
  'favorite',
  'plant',
  'package',
  'rocket',
  'camera',
  'coffee',
  'game',
  'idea',
  'security',
  'database',
  'cloud',
  'home',
  'shopping',
]);
export type ProjectIconName = z.infer<typeof ProjectIconNameSchema>;

export const ProjectIconColorSchema = z.enum([
  'neutral',
  'red',
  'orange',
  'amber',
  'green',
  'blue',
  'violet',
  'pink',
]);
export type ProjectIconColor = z.infer<typeof ProjectIconColorSchema>;

export const ProjectIconPreferenceSchema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('automatic') }),
  z.object({
    kind: z.literal('emoji'),
    value: z
      .string()
      .min(1)
      .max(64)
      .refine(
        (value) => !/[\u0000-\u001f\u007f]/.test(value),
        'Emoji contains control characters.',
      ),
  }),
  z.object({ kind: z.literal('icon'), name: ProjectIconNameSchema, color: ProjectIconColorSchema }),
]);
export type ProjectIconPreference = z.infer<typeof ProjectIconPreferenceSchema>;

export const ProjectAutomaticIconSchema = z.object({
  source: z.enum(['local', 'github']),
  mimeType: z.enum([
    'image/png',
    'image/jpeg',
    'image/gif',
    'image/webp',
    'image/svg+xml',
    'image/x-icon',
  ]),
  revision: z.string().regex(/^[0-9a-f]{64}$/),
});
export type ProjectAutomaticIcon = z.infer<typeof ProjectAutomaticIconSchema>;

export const ProjectIconImageSchema = z.object({
  data: z.string().max(700_000),
  mimeType: ProjectAutomaticIconSchema.shape.mimeType,
});
export type ProjectIconImage = z.infer<typeof ProjectIconImageSchema>;

export const ProjectSchema = z.object({
  id: ProjectIdSchema,
  name: z.string().min(1),
  rootPath: z.string().min(1),
  vcs: ProjectVcsSchema,
  iconPreference: ProjectIconPreferenceSchema.default({ kind: 'automatic' }),
  automaticIcon: ProjectAutomaticIconSchema.nullable().default(null),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type Project = z.infer<typeof ProjectSchema>;

export const ProjectHostBindingSchema = z.object({
  id: ProjectHostBindingIdSchema,
  projectId: ProjectIdSchema,
  host: ExecutionHostSchema,
  rootPath: z.string().min(1).max(4096),
  workRootPath: z.string().min(1).max(4096).nullable(),
  vcs: ProjectVcsSchema,
  state: z.enum(['ready', 'setting-up', 'error']),
  pathFlavor: z.enum(['posix', 'win32']),
  remoteProjectId: ProjectIdSchema.optional(),
  label: z.string().min(1).max(4096).optional(),
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type ProjectHostBinding = z.infer<typeof ProjectHostBindingSchema>;

export const WorkspaceAvailabilitySchema = z.enum(['available', 'unavailable']);
export type WorkspaceAvailability = z.infer<typeof WorkspaceAvailabilitySchema>;

export const WorkspaceSchema = z.object({
  id: WorkspaceIdSchema,
  projectId: ProjectIdSchema,
  bindingId: ProjectHostBindingIdSchema.optional(),
  path: z.string().min(1),
  branch: z.string().min(1).nullable(),
  head: z.string().min(1).nullable(),
  isMainWorktree: z.boolean(),
  availability: WorkspaceAvailabilitySchema,
  displayName: WorkspaceDisplayNameSchema.nullable().optional(),
});
export type Workspace = z.infer<typeof WorkspaceSchema>;

export const ProjectWithWorkspacesSchema = z.object({
  project: ProjectSchema,
  workspaces: z.array(WorkspaceSchema),
  hostBindings: z.array(ProjectHostBindingSchema).optional(),
});
export type ProjectWithWorkspaces = z.infer<typeof ProjectWithWorkspacesSchema>;

export const ProjectAddModeSchema = z.enum(['detect', 'initialize-git', 'folder']);
export type ProjectAddMode = z.infer<typeof ProjectAddModeSchema>;

export const ProjectAddInputSchema = z.object({
  path: z.string().min(1).max(4096),
  mode: ProjectAddModeSchema,
});
export type ProjectAddInput = z.infer<typeof ProjectAddInputSchema>;

export const ProjectAddResultSchema = z.discriminatedUnion('status', [
  z.object({
    status: z.literal('added'),
    project: ProjectWithWorkspacesSchema,
    // Remote imports identify the host-owned Workspace to activate in mixed Projects.
    workspaceId: WorkspaceIdSchema.optional(),
  }),
  z.object({ status: z.literal('confirmation-required'), path: z.string().min(1) }),
]);
export type ProjectAddResult = z.infer<typeof ProjectAddResultSchema>;

const PROJECT_CLONE_URL_PROTOCOLS = new Set(['http:', 'https:', 'ssh:', 'git:', 'file:']);
const PROJECT_CLONE_SCP_URL = /^(?:[^@\s/:]+@)?(?:\[[^\]]+\]|[^\s/:]+):([^\s]+)$/;
const ABSOLUTE_FILESYSTEM_PATH = /^(?:\/|[A-Za-z]:[\\/]|\\\\)/;
const WINDOWS_RESERVED_PROJECT_NAME =
  /^(?:con|prn|aux|nul|clock\$|conin\$|conout\$|com[1-9]|lpt[1-9])(?:\..*)?$/i;

export interface ProjectCloneRemoteDetails {
  directoryName: string;
}

/** Validates one portable directory segment across Hearth's supported desktop platforms. */
function isSafeProjectDirectoryName(name: string): boolean {
  return (
    name.length > 0 &&
    name.length <= 255 &&
    name !== '.' &&
    name !== '..' &&
    !/[\u0000-\u001f<>:"/\\|?*]/.test(name) &&
    !/[. ]$/.test(name) &&
    !WINDOWS_RESERVED_PROJECT_NAME.test(name)
  );
}

/** Validates a supported Git remote and derives its portable clone directory name. */
export function parseProjectCloneRemoteUrl(
  remoteUrl: string,
): ProjectCloneRemoteDetails | undefined {
  if (
    remoteUrl.length === 0 ||
    remoteUrl.length > 4096 ||
    remoteUrl !== remoteUrl.trim() ||
    remoteUrl.startsWith('-') ||
    /^[A-Za-z][A-Za-z0-9+.-]*::/i.test(remoteUrl)
  ) {
    return undefined;
  }

  const valueForName = remoteUrl.replace(/[?#].*$/, '').replace(/[\\/]+$/, '');
  const protocolMatch = /^([A-Za-z][A-Za-z0-9+.-]*):\/\//.exec(remoteUrl);
  let segment: string | undefined;
  if (protocolMatch) {
    try {
      const parsed = new URL(remoteUrl);
      if (!PROJECT_CLONE_URL_PROTOCOLS.has(parsed.protocol) || parsed.password) return undefined;
      segment = new URL(valueForName).pathname.split('/').filter(Boolean).at(-1);
    } catch {
      return undefined;
    }
  } else {
    const scpLike = PROJECT_CLONE_SCP_URL.exec(valueForName);
    segment = scpLike?.[1]?.split('/').filter(Boolean).at(-1);
  }

  if (!segment) return undefined;
  try {
    segment = decodeURIComponent(segment);
  } catch {
    return undefined;
  }
  const directoryName = segment.replace(/\.git$/i, '').trim();
  return isSafeProjectDirectoryName(directoryName) ? { directoryName } : undefined;
}

/** Accepts explicit Git transports while rejecting helper, option, and password injection forms. */
export const ProjectCloneRemoteUrlSchema = z
  .string()
  .refine((remoteUrl) => parseProjectCloneRemoteUrl(remoteUrl) !== undefined, {
    message: 'Unsupported Git remote URL.',
  });

/** Restricts Project parent directories to explicit absolute paths or the current user's home directory. */
export const ProjectParentPathSchema = z
  .string()
  .min(1)
  .max(4096)
  .refine(
    (parentPath) => parentPath.startsWith('~/') || ABSOLUTE_FILESYSTEM_PATH.test(parentPath),
    {
      message: 'Project parent path must be absolute or start with ~/.',
    },
  );

export const ProjectOperationIdSchema = z.string().uuid().brand<'ProjectOperationId'>();
export type ProjectOperationId = z.infer<typeof ProjectOperationIdSchema>;

export const ProjectCloneInputSchema = z.object({
  operationId: ProjectOperationIdSchema,
  remoteUrl: ProjectCloneRemoteUrlSchema,
  parentPath: ProjectParentPathSchema,
});
export type ProjectCloneInput = z.infer<typeof ProjectCloneInputSchema>;

export const ProjectHostBindInputSchema = z.object({
  projectId: ProjectIdSchema,
  connectionProfileId: ExecutionHostSchema.options[1].shape.connectionProfileId,
  operationId: z.string().uuid(),
  source: z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('existing'), path: z.string().min(1).max(4096) }),
    z.object({ kind: z.literal('clone'), input: ProjectCloneInputSchema }),
  ]),
});
export type ProjectHostBindInput = z.infer<typeof ProjectHostBindInputSchema>;

export const ProjectCreateNameSchema = z
  .string()
  .min(1)
  .max(255)
  .refine((name) => name === name.trim() && isSafeProjectDirectoryName(name), {
    message: 'Project name must be a safe directory name.',
  });

export const ProjectCreateInputSchema = z.object({
  name: ProjectCreateNameSchema,
  parentPath: ProjectParentPathSchema,
});
export type ProjectCreateInput = z.infer<typeof ProjectCreateInputSchema>;

/** Creates a desktop Project from an authoritative checkout on an SSH host. */
export const RemoteProjectAddInputSchema = z.object({
  connectionProfileId: ExecutionHostSchema.options[1].shape.connectionProfileId,
  operationId: z.string().uuid(),
  source: z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('existing'), input: ProjectAddInputSchema }),
    z.object({ kind: z.literal('clone'), input: ProjectCloneInputSchema }),
    z.object({ kind: z.literal('create'), input: ProjectCreateInputSchema }),
  ]),
});
export type RemoteProjectAddInput = z.infer<typeof RemoteProjectAddInputSchema>;
export const ProjectDirectoryInputSchema = z.object({ path: z.string().min(1).max(4096) });
export const RemoteProjectDirectoryInputSchema = ProjectDirectoryInputSchema.extend({
  connectionProfileId: ExecutionHostSchema.options[1].shape.connectionProfileId,
});
export type RemoteProjectDirectoryInput = z.infer<typeof RemoteProjectDirectoryInputSchema>;
export const ProjectDirectoryResultSchema = z.object({
  path: z.string().min(1),
  parentPath: z.string().nullable(),
  pathFlavor: z.enum(['posix', 'win32']),
  entries: z.array(z.object({ name: z.string(), path: z.string() })).max(10000),
});
export type ProjectDirectoryResult = z.infer<typeof ProjectDirectoryResultSchema>;

export const ProjectUpdateInputSchema = z.object({
  projectId: ProjectIdSchema,
  name: ProjectDisplayNameSchema,
  iconPreference: ProjectIconPreferenceSchema.optional(),
});
export type ProjectUpdateInput = z.infer<typeof ProjectUpdateInputSchema>;

export const ProjectIconReadInputSchema = z.object({ projectId: ProjectIdSchema });
export type ProjectIconReadInput = z.infer<typeof ProjectIconReadInputSchema>;

export const WorkspaceCreateInputSchema = z.object({
  operationId: z.string().uuid().optional(),
  projectId: ProjectIdSchema,
  bindingId: ProjectHostBindingIdSchema.optional(),
  name: WorkspaceDisplayNameSchema.optional(),
  baseRef: z.string().trim().min(1).max(1_100).optional(),
  branchName: z.string().trim().min(1).max(1_024).optional(),
  reuseExistingBranch: z.boolean().default(false),
});
export type WorkspaceCreateInput = z.infer<typeof WorkspaceCreateInputSchema>;

export const WorkspaceCreateReferenceSchema = z.object({
  name: z.string().min(1).max(1_024),
  fullName: z.string().min(1).max(1_100),
  kind: z.enum(['local', 'remote']),
  checkedOut: z.boolean(),
});
export type WorkspaceCreateReference = z.infer<typeof WorkspaceCreateReferenceSchema>;

export const WorkspaceCreateOptionsSchema = z.object({
  suggestedName: WorkspaceDisplayNameSchema,
  defaultBaseRef: z.string().min(1).max(1_100).nullable(),
  fetchWarning: z.string().max(2_000).nullable(),
});
export type WorkspaceCreateOptions = z.infer<typeof WorkspaceCreateOptionsSchema>;

export const WorkspaceReferenceSearchInputSchema = z.object({
  projectId: ProjectIdSchema,
  bindingId: ProjectHostBindingIdSchema.optional(),
  query: z.string().trim().max(256).default(''),
  cursor: z.string().min(1).max(1_100).nullable().default(null),
  limit: z.number().int().min(1).max(100).default(50),
});
export type WorkspaceReferenceSearchInput = z.infer<typeof WorkspaceReferenceSearchInputSchema>;

export const WorkspaceReferenceSearchResultSchema = z.object({
  references: z.array(WorkspaceCreateReferenceSchema).max(100),
  nextCursor: z.string().min(1).max(1_100).nullable(),
});
export type WorkspaceReferenceSearchResult = z.infer<typeof WorkspaceReferenceSearchResultSchema>;

export const WorkspaceCreateResultSchema = z.object({
  project: ProjectWithWorkspacesSchema,
  workspace: WorkspaceSchema,
  warning: z.string().max(2_000).nullable(),
});
export type WorkspaceCreateResult = z.infer<typeof WorkspaceCreateResultSchema>;

export const WorkspaceUpdateInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  displayName: WorkspaceDisplayNameSchema,
});
export type WorkspaceUpdateInput = z.infer<typeof WorkspaceUpdateInputSchema>;

export const WorkspaceRemovalBlockerSchema = z.enum([
  'main-worktree',
  'dirty-files',
  'dirty-draft',
  'running-terminal',
  'running-agent',
]);
export type WorkspaceRemovalBlocker = z.infer<typeof WorkspaceRemovalBlockerSchema>;

export const WorkspaceRemoveInspectionSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  path: z.string().min(1),
  branch: z.string().min(1).nullable(),
  defaultBaseRef: z.string().min(1).max(1_100).nullable(),
  mergeStatus: z.enum(['merged', 'unmerged', 'unknown']),
  blockers: z.array(WorkspaceRemovalBlockerSchema),
});
export type WorkspaceRemoveInspection = z.infer<typeof WorkspaceRemoveInspectionSchema>;

export const WorkspaceRemoveInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  deleteBranch: z.boolean().default(false),
  deleteWorktree: z.boolean().default(false),
});
export type WorkspaceRemoveInput = z.infer<typeof WorkspaceRemoveInputSchema>;

export const WorkspaceRemoveResultSchema = z.object({
  projects: z.array(ProjectWithWorkspacesSchema),
  deletedBranch: z.string().nullable(),
  preservedBranch: z
    .object({
      branchName: z.string().min(1).max(1_024),
      head: z.string().min(1).nullable(),
    })
    .nullable(),
});
export type WorkspaceRemoveResult = z.infer<typeof WorkspaceRemoveResultSchema>;

export const ProjectRemoveInspectionSchema = z.object({
  projectId: ProjectIdSchema,
  blockers: z.array(WorkspaceRemovalBlockerSchema),
});
export type ProjectRemoveInspection = z.infer<typeof ProjectRemoveInspectionSchema>;

export const ProjectCloneProgressPhaseSchema = z.enum([
  'preparing',
  'enumerating-objects',
  'counting-objects',
  'compressing-objects',
  'receiving-objects',
  'resolving-deltas',
  'updating-files',
  'checking-out-files',
  'cloning',
  'finalizing',
]);
export type ProjectCloneProgressPhase = z.infer<typeof ProjectCloneProgressPhaseSchema>;

export const ProjectCloneProgressEventSchema = z.object({
  type: z.literal('project.clone.progress'),
  host: ExecutionHostSchema.optional(),
  operationId: ProjectOperationIdSchema,
  phase: ProjectCloneProgressPhaseSchema,
  percent: z.number().int().min(0).max(100),
});
export type ProjectCloneProgressEvent = z.infer<typeof ProjectCloneProgressEventSchema>;

export const PlaceholderTabKindSchema = z.enum(['chat', 'terminal', 'browser', 'file']);
export type PlaceholderTabKind = z.infer<typeof PlaceholderTabKindSchema>;

/**
 * Keeps unknown future tab kinds recoverable instead of discarding their session data.
 * Known kinds remain available through PlaceholderTabKindSchema for creation commands.
 */
export const PlaceholderTabSchema = z
  .object({
    id: z.string().min(1),
    kind: z.string().min(1),
    title: z.string().min(1),
    status: z.literal('placeholder'),
    createdAt: z.string().datetime(),
  })
  .passthrough();
export type PlaceholderTab = z.infer<typeof PlaceholderTabSchema>;

/** Binds one Workspace tab to exactly one durable Thread for the tab's lifetime. */
export const ChatTabSchema = z.object({
  id: z.string().min(1),
  kind: z.literal('chat'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema,
  createdAt: z.string().datetime(),
});
export type ChatTab = z.infer<typeof ChatTabSchema>;

/** Opens one child execution as a read-only Workspace surface. */
export const SubagentTabSchema = z.object({
  id: z.string().min(1),
  kind: z.literal('subagent'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  parentThreadId: ThreadIdSchema,
  agentId: z.string().min(1),
  createdAt: z.string().datetime(),
});
export type SubagentTab = z.infer<typeof SubagentTabSchema>;

export const BrowserViewportSchema = z.discriminatedUnion('mode', [
  z.object({ mode: z.literal('fill') }),
  z.object({
    mode: z.literal('responsive'),
    width: z.number().int().min(320).max(3_840),
    height: z.number().int().min(240).max(2_160),
  }),
]);
export type BrowserViewport = z.infer<typeof BrowserViewportSchema>;

const BrowserFaviconUrlSchema = z
  .string()
  .url()
  .max(4_096)
  .refine((value) => /^https?:\/\//i.test(value));

export const BrowserRecentEntrySchema = z.object({
  url: z.string().url().max(16_384),
  title: z.string().min(1).max(512).optional(),
  faviconUrl: BrowserFaviconUrlSchema.optional(),
});
export type BrowserRecentEntry = z.infer<typeof BrowserRecentEntrySchema>;

/** Persists only reconstructable browser state; page contents remain owned by Chromium. */
export const BrowserTabSchema = z.object({
  id: z.string().min(1),
  kind: z.literal('browser'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  url: z.string().min(1).max(16_384),
  profileId: z.string().min(1).max(128),
  viewport: BrowserViewportSchema,
  zoom: z.number().min(0.25).max(5),
  colorScheme: z.enum(['system', 'light', 'dark']),
  faviconUrl: BrowserFaviconUrlSchema.optional(),
  createdAt: z.string().datetime(),
});
export type BrowserTab = z.infer<typeof BrowserTabSchema>;

export const BrowserPendingReferenceSchema = z.object({
  id: z.string().min(1),
  url: z.string().max(16_384),
  selector: z.string().min(1).max(4_096),
  tagName: z.string().min(1).max(128),
  text: z.string().max(2_000),
  createdAt: z.string().datetime(),
});
export type BrowserPendingReference = z.infer<typeof BrowserPendingReferenceSchema>;

export const FileTabViewModeSchema = z.enum(['source', 'preview', 'split']);
export type FileTabViewMode = z.infer<typeof FileTabViewModeSchema>;

/** Persists the file identity and only the unsaved content required for crash recovery. */
export const FileTabSchema = z.object({
  id: z.string().min(1),
  kind: z.literal('file'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  relativePath: z.string().min(1).max(4096),
  /** External read-only identity; relativePath holds a display basename and is never used for external IO. */
  externalPath: z
    .string()
    .min(1)
    .max(32_768)
    .refine((path) => !path.includes('\0') && ABSOLUTE_FILESYSTEM_PATH.test(path))
    .optional(),
  viewMode: FileTabViewModeSchema,
  dirtyDraftContent: z.string().optional(),
  diskBaseline: FileDiskBaselineSchema.optional(),
  createdAt: z.string().datetime(),
});
export type FileTab = z.infer<typeof FileTabSchema>;

const GitDiffTabBodySchema = z.object({
  id: z.string().min(1),
  kind: z.literal('git-diff'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  collection: z.enum(['uncommitted', 'commit', 'turn']).optional(),
  expandAll: z.boolean().optional(),
  // Explicit navigation must be distinguishable from a refreshed Workspace snapshot.
  focusRequest: z.string().optional(),
  source: z.discriminatedUnion('kind', [
    z.object({
      kind: z.literal('status'),
      area: z.enum(['conflict', 'staged', 'unstaged', 'untracked']),
      path: z.string().min(1).max(4096),
      previousPath: z.string().min(1).max(4096).optional(),
    }),
    z.object({
      kind: z.literal('committed'),
      target: z.string().min(1).max(1024),
      path: z.string().min(1).max(4096),
      previousPath: z.string().min(1).max(4096).optional(),
    }),
    z.object({
      kind: z.literal('commit'),
      commit: z.string().min(1).max(1024),
      path: z.string().min(1).max(4096),
      previousPath: z.string().min(1).max(4096).optional(),
    }),
    z.object({
      kind: z.literal('chat-activity'),
      threadId: ThreadIdSchema,
      activityId: z.string().min(1),
      turnId: TurnIdSchema.optional(),
      path: z.string().min(1).max(4096),
      previousPath: z.string().min(1).max(4096).optional(),
    }),
  ]),
  dirtyDraftContent: z.string().optional(),
  diskBaseline: FileDiskBaselineSchema.optional(),
  createdAt: z.string().datetime(),
});

export const GitDiffTabSchema = GitDiffTabBodySchema.transform(
  (tab): z.output<typeof GitDiffTabBodySchema> => {
    if (tab.source.kind === 'status' && tab.source.area === 'unstaged') return tab;
    const { dirtyDraftContent: _draft, diskBaseline: _baseline, ...readOnlyTab } = tab;
    return readOnlyTab;
  },
);
export type GitDiffTab = z.infer<typeof GitDiffTabSchema>;

export const WorkspaceSidebarToolSchema = z.preprocess(
  (value) => (value === 'simulator' ? 'file-explorer' : value),
  z.enum(['file-explorer', 'source-control']),
);
export type WorkspaceSidebarTool = z.infer<typeof WorkspaceSidebarToolSchema>;

export const WorkspaceTabGroupIdSchema = z.string().min(1).brand<'WorkspaceTabGroupId'>();
export type WorkspaceTabGroupId = z.infer<typeof WorkspaceTabGroupIdSchema>;

/** Requests one ordinary Terminal tab whose first process is an enabled Provider CLI. */
export const TerminalProviderTabCreateInputSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  tabId: TerminalTabIdSchema,
  paneId: TerminalPaneIdSchema,
  targetGroupId: WorkspaceTabGroupIdSchema,
  providerInstanceId: ProviderInstanceIdSchema,
});
export type TerminalProviderTabCreateInput = z.infer<typeof TerminalProviderTabCreateInputSchema>;

export const WorkspaceTabGroupSchema = z.object({
  id: WorkspaceTabGroupIdSchema,
  tabIds: z.array(z.string().min(1)),
  activeTabId: z.string().min(1).nullable(),
  /** Most recently activated first; optional for snapshots saved before activation tracking. */
  activationHistory: z.array(z.string().min(1)).optional(),
  /** Identifies the single replaceable File, Chat, or Git Diff tab in this main Group. */
  previewTabId: z.string().min(1).nullable().default(null),
});
export type WorkspaceTabGroup = z.infer<typeof WorkspaceTabGroupSchema>;

export type WorkspaceTabGroupLayoutNode =
  | { kind: 'leaf'; groupId: WorkspaceTabGroupId }
  | {
      kind: 'split';
      direction: 'horizontal' | 'vertical';
      ratio: number;
      first: WorkspaceTabGroupLayoutNode;
      second: WorkspaceTabGroupLayoutNode;
    };

export const WorkspaceTabGroupLayoutNodeSchema: z.ZodType<WorkspaceTabGroupLayoutNode> = z.lazy(
  () =>
    z.discriminatedUnion('kind', [
      z.object({ kind: z.literal('leaf'), groupId: WorkspaceTabGroupIdSchema }),
      z.object({
        kind: z.literal('split'),
        direction: z.enum(['horizontal', 'vertical']),
        ratio: z.number().min(0.15).max(0.85),
        first: WorkspaceTabGroupLayoutNodeSchema,
        second: WorkspaceTabGroupLayoutNodeSchema,
      }),
    ]),
);

/** An ordinary movable device view; its Thread ownership survives tab moves. */
export const SimulatorTabSchema = z.object({
  id: z.string().min(1),
  kind: z.literal('simulator'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  threadId: ThreadIdSchema.nullable(),
  createdAt: z.string().datetime(),
});
export type SimulatorTab = z.infer<typeof SimulatorTabSchema>;

export const WorkspaceTabSchema = z.union([
  TerminalTabSchema,
  FileTabSchema,
  GitDiffTabSchema,
  ChatTabSchema,
  SubagentTabSchema,
  BrowserTabSchema,
  SimulatorTabSchema,
  PlaceholderTabSchema,
]);
export type WorkspaceTab = z.infer<typeof WorkspaceTabSchema>;

const WorkspaceBrowserStateSchema = z.preprocess(
  (input) => {
    if (!input || typeof input !== 'object' || Array.isArray(input)) return input;
    const browser = input as Record<string, unknown>;
    if (
      Object.prototype.hasOwnProperty.call(browser, 'recentEntries') ||
      !Array.isArray(browser.recentUrls)
    )
      return browser;
    return {
      ...browser,
      recentEntries: browser.recentUrls.flatMap((url) =>
        typeof url === 'string' ? [{ url }] : [],
      ),
    };
  },
  z.object({
    pendingReferences: z.array(BrowserPendingReferenceSchema).max(20),
    recentEntries: z.array(BrowserRecentEntrySchema).max(20).default([]),
  }),
);

const WorkspaceSidebarStateSchema = z
  .object({
    visible: z.boolean(),
    width: z.number().int().min(240),
    openTools: z.array(WorkspaceSidebarToolSchema).max(2).default([]),
    itemOrder: z.array(z.string().min(1)).default([]),
    activeTool: WorkspaceSidebarToolSchema.nullable().default(null),
    tabIds: z.array(z.string().min(1)).default([]),
    activeTabId: z.string().min(1).nullable().default(null),
    sourceControl: z
      .object({
        viewMode: z.enum(['tree', 'list']),
        historyViewMode: z.enum(['tree', 'list']).default('tree'),
        collapsedSections: z.array(z.enum(['changes', 'commits', 'branches', 'remotes'])).max(4),
        collapsedChangeAreas: z
          .array(z.enum(['conflict', 'committed', 'staged', 'unstaged', 'untracked']))
          .max(5)
          .default([]),
        sectionHeights: z
          .object({
            commits: z.number().int().min(160).max(4096).nullable(),
            branches: z.number().int().min(160).max(4096).nullable(),
            remotes: z.number().int().min(144).max(4096).nullable(),
          })
          .default({ commits: null, branches: null, remotes: null }),
        targetBranch: z.string().min(1).max(1024).nullable(),
        historyFollowComparison: z.boolean().default(true),
        historyRefFilter: z
          .discriminatedUnion('mode', [
            z.object({ mode: z.enum(['auto', 'all']) }),
            z.object({
              mode: z.literal('custom'),
              refs: z.array(z.string().min(1).max(1_100)).min(1).max(100),
            }),
          ])
          .default({ mode: 'auto' }),
        collapsedBranchPaths: z.array(z.string().min(1).max(1024)).max(200).default([]),
      })
      .default({
        viewMode: 'tree',
        historyViewMode: 'tree',
        collapsedSections: ['commits', 'branches', 'remotes'],
        collapsedChangeAreas: [],
        sectionHeights: { commits: null, branches: null, remotes: null },
        targetBranch: null,
        historyFollowComparison: true,
        historyRefFilter: { mode: 'auto' },
        collapsedBranchPaths: [],
      }),
  })
  .transform((sidebar) => {
    const members = [...sidebar.openTools, ...sidebar.tabIds];
    const itemOrder = [
      ...new Set([...sidebar.itemOrder.filter((id) => members.includes(id)), ...members]),
    ];
    const openTools = itemOrder.filter((id): id is WorkspaceSidebarTool =>
      sidebar.openTools.includes(id as WorkspaceSidebarTool),
    );
    const activeTool =
      sidebar.activeTool && openTools.includes(sidebar.activeTool)
        ? sidebar.activeTool
        : (openTools[0] ?? null);
    return {
      ...sidebar,
      openTools,
      itemOrder,
      tabIds: itemOrder.filter((id) => sidebar.tabIds.includes(id)),
      activeTool,
      activeTabId: sidebar.activeTabId ?? (activeTool ? null : (sidebar.tabIds[0] ?? null)),
      visible: sidebar.visible && (openTools.length > 0 || sidebar.tabIds.length > 0),
    };
  });

const WorkspaceSessionBodySchema = z.object({
  workspaceId: WorkspaceIdSchema,
  tabs: z.array(WorkspaceTabSchema),
  activeTabId: z.string().min(1).nullable(),
  browser: WorkspaceBrowserStateSchema.default({ pendingReferences: [], recentEntries: [] }),
  sidebar: WorkspaceSidebarStateSchema,
  tabGroups: z.array(WorkspaceTabGroupSchema).min(1).max(4),
  mainLayout: WorkspaceTabGroupLayoutNodeSchema,
  focusedGroupId: WorkspaceTabGroupIdSchema,
  updatedAt: z.string().datetime(),
});

/** Enforces the bounded layout and unique Tab placement persisted by the Workspace. */
function validateWorkspaceLayout(
  session: z.infer<typeof WorkspaceSessionBodySchema>,
  context: z.RefinementCtx,
): void {
  const groupIds = new Set<string>(session.tabGroups.map((group) => group.id));
  const leafIds: string[] = [];
  let maximumDepth = 0;
  const visit = (node: WorkspaceTabGroupLayoutNode, depth: number): void => {
    maximumDepth = Math.max(maximumDepth, depth);
    if (node.kind === 'leaf') leafIds.push(node.groupId);
    else {
      visit(node.first, depth + 1);
      visit(node.second, depth + 1);
    }
  };
  visit(session.mainLayout, 0);
  if (groupIds.size !== session.tabGroups.length) {
    context.addIssue({ code: 'custom', message: 'Workspace Tab Group identities must be unique.' });
  }
  if (maximumDepth > 2)
    context.addIssue({ code: 'custom', message: 'Workspace layout exceeds two split levels.' });
  if (leafIds.length > 4)
    context.addIssue({ code: 'custom', message: 'Workspace layout exceeds four Tab Groups.' });
  if (new Set(leafIds).size !== leafIds.length || leafIds.some((id) => !groupIds.has(id))) {
    context.addIssue({
      code: 'custom',
      message: 'Workspace layout contains invalid Tab Group references.',
    });
  }
  if (
    leafIds.some((id) => !groupIds.has(id)) ||
    session.tabGroups.some((group) => !leafIds.includes(group.id))
  ) {
    context.addIssue({
      code: 'custom',
      message: 'Workspace Tab Groups must match the layout leaves.',
    });
  }
  if (!groupIds.has(session.focusedGroupId)) {
    context.addIssue({ code: 'custom', message: 'Focused Tab Group must exist.' });
  }

  const tabsById = new Map(session.tabs.map((tab) => [tab.id, tab]));
  if (tabsById.size !== session.tabs.length) {
    context.addIssue({ code: 'custom', message: 'Workspace Tab identities must be unique.' });
  }
  const placements = [
    ...session.tabGroups.flatMap((group) => group.tabIds),
    ...session.sidebar.tabIds,
  ];
  if (
    placements.length !== new Set(placements).size ||
    placements.some((id) => !tabsById.has(id))
  ) {
    context.addIssue({ code: 'custom', message: 'Workspace Tabs must have one valid placement.' });
  }
  if (session.tabs.some((tab) => !placements.includes(tab.id))) {
    context.addIssue({ code: 'custom', message: 'Every Workspace Tab must have a placement.' });
  }
  for (const group of session.tabGroups) {
    if (
      (group.tabIds.length === 0) !== (group.activeTabId === null) ||
      (group.activeTabId !== null && !group.tabIds.includes(group.activeTabId))
    ) {
      context.addIssue({
        code: 'custom',
        message: 'Active Group Tab must belong to its Tab Group.',
      });
    }
    if (group.previewTabId !== null) {
      const previewTab = tabsById.get(group.previewTabId);
      if (
        !group.tabIds.includes(group.previewTabId) ||
        !previewTab ||
        !['file', 'chat', 'git-diff', 'subagent'].includes(previewTab.kind) ||
        !('status' in previewTab) ||
        previewTab.status !== 'ready'
      ) {
        context.addIssue({
          code: 'custom',
          message: 'Preview Tab must be an eligible Tab in its Tab Group.',
        });
      }
    }
  }
  if (
    session.tabGroups.length > 1 &&
    session.tabGroups.some((group) => group.tabIds.length === 0)
  ) {
    context.addIssue({ code: 'custom', message: 'Only a sole root Tab Group may be empty.' });
  }
  if (
    (session.tabs.length === 0) !== (session.activeTabId === null) ||
    (session.activeTabId !== null && !tabsById.has(session.activeTabId))
  ) {
    context.addIssue({
      code: 'custom',
      message: 'Active Workspace Tab must exist when content Tabs are open.',
    });
  }
  if (
    session.sidebar.activeTabId !== null &&
    !session.sidebar.tabIds.includes(session.sidebar.activeTabId)
  ) {
    context.addIssue({ code: 'custom', message: 'Active Sidebar Tab must belong to the Sidebar.' });
  }
  const sidebarKinds = new Set([
    'terminal',
    'browser',
    'file',
    'git-diff',
    'subagent',
    'simulator',
  ]);
  if (session.sidebar.tabIds.some((id) => !sidebarKinds.has(tabsById.get(id)?.kind ?? ''))) {
    context.addIssue({ code: 'custom', message: 'The Sidebar contains an unsupported Tab kind.' });
  }
}

export const WorkspaceSessionSchema = WorkspaceSessionBodySchema.extend({
  schemaVersion: z.literal(1),
}).superRefine(validateWorkspaceLayout);
export type WorkspaceSession = z.infer<typeof WorkspaceSessionSchema>;
/** Accepts a persisted or hand-built snapshot whose defaulted preference groups are filled in during parsing. */
export type WorkspaceSessionInput = z.input<typeof WorkspaceSessionSchema>;

/** Returns the Runtime-owned Workspace snapshot after creating a Provider Terminal tab. */
export const TerminalProviderTabCreateResultSchema = z.object({
  workspaceSession: WorkspaceSessionSchema,
});
export type TerminalProviderTabCreateResult = z.infer<typeof TerminalProviderTabCreateResultSchema>;

/** Locates one persisted editable draft without transferring its content eagerly. */
export const WorkspaceDirtyDraftRefSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  tabId: z.string().min(1),
  owner: z.enum(['file', 'git-diff']),
  relativePath: z.string().min(1).max(4096),
  diskBaseline: FileDiskBaselineSchema.optional(),
});
export type WorkspaceDirtyDraftRef = z.infer<typeof WorkspaceDirtyDraftRefSchema>;

export const ApplicationViewSchema = z.enum(['workspace', 'standalone-chat']);
export type ApplicationView = z.infer<typeof ApplicationViewSchema>;

export const ApplicationSessionSchema = z.object({
  schemaVersion: z.literal(1),
  currentProjectId: ProjectIdSchema.nullable(),
  currentWorkspaceId: WorkspaceIdSchema.nullable(),
  currentView: ApplicationViewSchema,
  standaloneChatStatus: z.literal('placeholder'),
  updatedAt: z.string().datetime(),
});
export type ApplicationSession = z.infer<typeof ApplicationSessionSchema>;
