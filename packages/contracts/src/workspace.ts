import { z } from 'zod';
import { FileDiskBaselineSchema } from './file-baseline.ts';
import { TerminalTabSchema } from './terminal.ts';
import { ThreadIdSchema } from './provider.ts';

export const ProjectIdSchema = z.string().min(1).brand<'ProjectId'>();
export type ProjectId = z.infer<typeof ProjectIdSchema>;

export const WorkspaceIdSchema = z.string().min(1).brand<'WorkspaceId'>();
export type WorkspaceId = z.infer<typeof WorkspaceIdSchema>;

export const ProjectVcsSchema = z.enum(['git', 'none']);
export type ProjectVcs = z.infer<typeof ProjectVcsSchema>;

export const ProjectSchema = z.object({
  id: ProjectIdSchema,
  name: z.string().min(1),
  rootPath: z.string().min(1),
  vcs: ProjectVcsSchema,
  createdAt: z.string().datetime(),
  updatedAt: z.string().datetime(),
});
export type Project = z.infer<typeof ProjectSchema>;

export const WorkspaceAvailabilitySchema = z.enum(['available', 'unavailable']);
export type WorkspaceAvailability = z.infer<typeof WorkspaceAvailabilitySchema>;

export const WorkspaceSchema = z.object({
  id: WorkspaceIdSchema,
  projectId: ProjectIdSchema,
  path: z.string().min(1),
  branch: z.string().min(1).nullable(),
  head: z.string().min(1).nullable(),
  isMainWorktree: z.boolean(),
  availability: WorkspaceAvailabilitySchema,
});
export type Workspace = z.infer<typeof WorkspaceSchema>;

export const ProjectWithWorkspacesSchema = z.object({
  project: ProjectSchema,
  workspaces: z.array(WorkspaceSchema),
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
  z.object({ status: z.literal('added'), project: ProjectWithWorkspacesSchema }),
  z.object({ status: z.literal('confirmation-required'), path: z.string().min(1) }),
]);
export type ProjectAddResult = z.infer<typeof ProjectAddResultSchema>;

const PROJECT_CLONE_URL_PROTOCOLS = new Set(['http:', 'https:', 'ssh:', 'git:', 'file:']);
const PROJECT_CLONE_SCP_URL = /^(?:[^@\s/:]+@)?(?:\[[^\]]+\]|[^\s/:]+):([^\s]+)$/;
const PROJECT_ABSOLUTE_PATH = /^(?:\/|[A-Za-z]:[\\/]|\\\\)/;
const WINDOWS_RESERVED_PROJECT_NAME = /^(?:con|prn|aux|nul|clock\$|conin\$|conout\$|com[1-9]|lpt[1-9])(?:\..*)?$/i;

export interface ProjectCloneRemoteDetails {
  directoryName: string;
}

/** Validates one portable directory segment across Hearth's supported desktop platforms. */
function isSafeProjectDirectoryName(name: string): boolean {
  return name.length > 0
    && name.length <= 255
    && name !== '.'
    && name !== '..'
    && !/[\u0000-\u001f<>:"/\\|?*]/.test(name)
    && !/[. ]$/.test(name)
    && !WINDOWS_RESERVED_PROJECT_NAME.test(name);
}

/** Validates a supported Git remote and derives its portable clone directory name. */
export function parseProjectCloneRemoteUrl(remoteUrl: string): ProjectCloneRemoteDetails | undefined {
  if (
    remoteUrl.length === 0
    || remoteUrl.length > 4096
    || remoteUrl !== remoteUrl.trim()
    || remoteUrl.startsWith('-')
    || /^[A-Za-z][A-Za-z0-9+.-]*::/i.test(remoteUrl)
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
export const ProjectCloneRemoteUrlSchema = z.string().refine(
  (remoteUrl) => parseProjectCloneRemoteUrl(remoteUrl) !== undefined,
  { message: 'Unsupported Git remote URL.' },
);

/** Restricts Project parent directories to explicit absolute paths or the current user's home directory. */
export const ProjectParentPathSchema = z.string().min(1).max(4096).refine(
  (parentPath) => parentPath.startsWith('~/') || PROJECT_ABSOLUTE_PATH.test(parentPath),
  { message: 'Project parent path must be absolute or start with ~/.' },
);

export const ProjectOperationIdSchema = z.string().uuid().brand<'ProjectOperationId'>();
export type ProjectOperationId = z.infer<typeof ProjectOperationIdSchema>;

export const ProjectCloneInputSchema = z.object({
  operationId: ProjectOperationIdSchema,
  remoteUrl: ProjectCloneRemoteUrlSchema,
  parentPath: ProjectParentPathSchema,
});
export type ProjectCloneInput = z.infer<typeof ProjectCloneInputSchema>;

export const ProjectCreateNameSchema = z.string().min(1).max(255).refine(
  (name) => name === name.trim() && isSafeProjectDirectoryName(name),
  { message: 'Project name must be a safe directory name.' },
);

export const ProjectCreateInputSchema = z.object({
  name: ProjectCreateNameSchema,
  parentPath: ProjectParentPathSchema,
});
export type ProjectCreateInput = z.infer<typeof ProjectCreateInputSchema>;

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
export const PlaceholderTabSchema = z.object({
  id: z.string().min(1),
  kind: z.string().min(1),
  title: z.string().min(1),
  status: z.literal('placeholder'),
  createdAt: z.string().datetime(),
}).passthrough();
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

export const BrowserViewportSchema = z.discriminatedUnion('mode', [
  z.object({ mode: z.literal('fill') }),
  z.object({ mode: z.literal('responsive'), width: z.number().int().min(320).max(3_840), height: z.number().int().min(240).max(2_160) }),
]);
export type BrowserViewport = z.infer<typeof BrowserViewportSchema>;

const BrowserFaviconUrlSchema = z.string().url().max(4_096).refine((value) => /^https?:\/\//i.test(value));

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

export const FileTabViewModeSchema = z.enum(['source', 'preview']);
export type FileTabViewMode = z.infer<typeof FileTabViewModeSchema>;

/** Persists the file identity and only the unsaved content required for crash recovery. */
export const FileTabSchema = z.object({
  id: z.string().min(1),
  kind: z.literal('file'),
  title: z.string().min(1),
  status: z.literal('ready'),
  workspaceId: WorkspaceIdSchema,
  relativePath: z.string().min(1).max(4096),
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
  source: z.discriminatedUnion('kind', [
    z.object({ kind: z.literal('status'), area: z.enum(['conflict', 'staged', 'unstaged', 'untracked']), path: z.string().min(1).max(4096), previousPath: z.string().min(1).max(4096).optional() }),
    z.object({ kind: z.literal('committed'), target: z.string().min(1).max(1024), path: z.string().min(1).max(4096), previousPath: z.string().min(1).max(4096).optional() }),
    z.object({ kind: z.literal('commit'), commit: z.string().min(1).max(1024), path: z.string().min(1).max(4096), previousPath: z.string().min(1).max(4096).optional() }),
  ]),
  dirtyDraftContent: z.string().optional(),
  diskBaseline: FileDiskBaselineSchema.optional(),
  createdAt: z.string().datetime(),
});

export const GitDiffTabSchema = GitDiffTabBodySchema.transform((tab): z.output<typeof GitDiffTabBodySchema> => {
  if (tab.source.kind === 'status' && tab.source.area === 'unstaged') return tab;
  const { dirtyDraftContent: _draft, diskBaseline: _baseline, ...readOnlyTab } = tab;
  return readOnlyTab;
});
export type GitDiffTab = z.infer<typeof GitDiffTabSchema>;

export const WorkspaceSidebarToolSchema = z.enum(['file-explorer', 'source-control', 'agent-chat-history']);
export type WorkspaceSidebarTool = z.infer<typeof WorkspaceSidebarToolSchema>;

export const WorkspaceTabSchema = z.union([TerminalTabSchema, FileTabSchema, GitDiffTabSchema, ChatTabSchema, BrowserTabSchema, PlaceholderTabSchema]);
export type WorkspaceTab = z.infer<typeof WorkspaceTabSchema>;

const WorkspaceBrowserStateSchema = z.preprocess((input) => {
  if (!input || typeof input !== 'object' || Array.isArray(input)) return input;
  const browser = input as Record<string, unknown>;
  if (Object.prototype.hasOwnProperty.call(browser, 'recentEntries') || !Array.isArray(browser.recentUrls)) return browser;
  return {
    ...browser,
    recentEntries: browser.recentUrls.flatMap((url) => typeof url === 'string' ? [{ url }] : []),
  };
}, z.object({
  pendingReferences: z.array(BrowserPendingReferenceSchema).max(20),
  recentEntries: z.array(BrowserRecentEntrySchema).max(20).default([]),
}));

const WorkspaceSessionBodySchema = z.object({
  workspaceId: WorkspaceIdSchema,
  tabs: z.array(WorkspaceTabSchema),
  activeTabId: z.string().min(1).nullable(),
  browser: WorkspaceBrowserStateSchema.default({ pendingReferences: [], recentEntries: [] }),
  sidebar: z.object({
    visible: z.boolean(),
    width: z.number().int().min(240),
    activeTool: WorkspaceSidebarToolSchema,
    sourceControl: z.object({
      viewMode: z.enum(['tree', 'list']),
      historyViewMode: z.enum(['tree', 'list']).default('tree'),
      collapsedSections: z.array(z.enum(['changes', 'commits', 'branches', 'remotes'])).max(4),
      collapsedChangeAreas: z.array(z.enum(['conflict', 'committed', 'staged', 'unstaged', 'untracked'])).max(5).default([]),
      sectionHeights: z.object({
        commits: z.number().int().min(160).max(4096).nullable(),
        branches: z.number().int().min(160).max(4096).nullable(),
        remotes: z.number().int().min(144).max(4096).nullable(),
      }).default({ commits: null, branches: null, remotes: null }),
      targetBranch: z.string().min(1).max(1024).nullable(),
      historyFollowComparison: z.boolean().default(true),
      historyRefFilter: z.discriminatedUnion('mode', [
        z.object({ mode: z.enum(['auto', 'all']) }),
        z.object({ mode: z.literal('custom'), refs: z.array(z.string().min(1).max(1_100)).min(1).max(100) }),
      ]).default({ mode: 'auto' }),
      collapsedBranchPaths: z.array(z.string().min(1).max(1024)).max(200).default([]),
    }).default({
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
  }),
  updatedAt: z.string().datetime(),
});

export const WorkspaceSessionSchema = WorkspaceSessionBodySchema.extend({ schemaVersion: z.literal(2) });
export type WorkspaceSession = z.infer<typeof WorkspaceSessionSchema>;

/** Locates one persisted editable draft without transferring its content eagerly. */
export const WorkspaceDirtyDraftRefSchema = z.object({
  workspaceId: WorkspaceIdSchema,
  tabId: z.string().min(1),
  owner: z.enum(['file', 'git-diff']),
  relativePath: z.string().min(1).max(4096),
  diskBaseline: FileDiskBaselineSchema.optional(),
});
export type WorkspaceDirtyDraftRef = z.infer<typeof WorkspaceDirtyDraftRefSchema>;

export const WorkspaceSessionV1Schema = WorkspaceSessionBodySchema.extend({ schemaVersion: z.literal(1) });
export type WorkspaceSessionV1 = z.infer<typeof WorkspaceSessionV1Schema>;

export const PersistedWorkspaceSessionSchema = z.union([WorkspaceSessionSchema, WorkspaceSessionV1Schema]);
/** Accepts older persisted snapshots whose newly introduced preference groups are defaulted during parsing. */
export type PersistedWorkspaceSession = z.input<typeof PersistedWorkspaceSessionSchema>;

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
