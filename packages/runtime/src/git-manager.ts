import { GitRemoteStatistics } from './git-remote-summary.ts';
import type { GitRemoteSummary } from '@hearth/contracts';
import { assertLocalWorkspace } from './workspace-execution.ts';
import { execFile } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { constants, existsSync } from 'node:fs';
import { lstat, open, readFile, readlink, realpath, stat } from 'node:fs/promises';
import { promisify } from 'node:util';
import { resolve } from 'node:path';

import {
  type GitExportPatchInput,
  type GitExportPatchResult,
  GitBranchDivergenceInputSchema,
  type GitBranchDivergenceInput,
  type GitBranchDivergence,
  FileRelativePathSchema,
  GitBranchSchema,
  GitBranchActionInputSchema,
  GitRemoteActionInputSchema,
  GitCompareResultSchema,
  GitDecorationResultSchema,
  GitDiffResultSchema,
  GitHistoryAuthorsResultSchema,
  GitHistoryContextSchema,
  GitHistoryCountResultSchema,
  GitHistoryFilterSchema,
  GitHistoryPageSchema,
  GitHistoryScopeSchema,
  GitHistorySelectionSchema,
  GitMutationResultSchema,
  GitRemoteSchema,
  GitStatusResultSchema,
  type GitBranchActionInput,
  type GitChangeInput,
  type GitCommitInput,
  type GitDiffSource,
  type GitChangedOrigin,
  type GitFileArea,
  type GitFileChange,
  type GitFileStatus,
  type GitRecoveryInput,
  type GitHistoryFilter,
  type GitHistoryItem,
  type GitHistoryReference,
  type GitHistoryScope,
  type GitHistorySelection,
  type GitRefChange,
  type GitRemoteActionInput,
  type GitTagCreateInput,
  type WorkspaceId,
} from '@hearth/contracts';

import { HearthRuntimeError } from './errors.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { RuntimeStorage } from './storage.ts';
import { assertContainedPath, resolveContainedEntryPath } from './workspace-path.ts';

const execFileAsync = promisify(execFile);
const GIT_TIMEOUT_MS = 30_000;
const GIT_REMOTE_TIMEOUT_MS = 120_000;
const GIT_OUTPUT_LIMIT = 16 * 1024 * 1024;
const GIT_EMPTY_TREE = '4b825dc642cb6eb9a060e54bf8d69288fbee4904';
const GIT_DECORATION_LIMIT = 1_000;
const GIT_HISTORY_PAGE_SIZE = 50;
const GIT_REMOTE_HEAD_DECORATION = /^refs\/remotes\/[^/]+\/HEAD(?:\s+->\s+.+)?$/;
const GIT_DIFF_LIMIT = 6_000_000;
const GIT_UNTRACKED_STAT_FILE_LIMIT = 2 * 1024 * 1024;
const GIT_UNTRACKED_STAT_TOTAL_LIMIT = 16 * 1024 * 1024;
const GIT_UNTRACKED_STAT_CONCURRENCY = 8;
const GIT_WATCH_INTERVAL_MS = 2_000;
const GIT_WATCH_REFS_DIGEST_TICKS = 30;
const GIT_CHANGE_DEBOUNCE_MS = 200;
const COMMIT_CONTEXT_SUMMARY_LIMIT = 6 * 1024;
const COMMIT_CONTEXT_READ_LIMIT = 10 * 1024 * 1024;
const COMMIT_CONTEXT_FILE_LIMIT = 2 * 1024 * 1024;

interface GitCommandResult {
  stdout: string;
  stderr: string;
  didHitOutputLimit?: boolean;
}

interface GitCommandOptions {
  signal?: AbortSignal;
  maxBuffer?: number;
  allowTruncatedOutput?: boolean;
}

interface HistoryCursor {
  scopeSignature: string;
  offset: number;
  filterSignature: string;
}

interface GitLineStats {
  additions: number;
  deletions: number;
}

type ParsedGitStatus = Omit<ReturnType<typeof GitStatusResultSchema.parse>, 'operation'>;

/** Builds the lightweight working-tree identity used by editable diff saves. */
function fileEtag(mtime: number, size: number): string {
  return `${mtime.toString(29)}-${size.toString(31)}`;
}

type DiffSnapshot =
  | {
      state: 'content';
      content: Buffer;
      baseline?: { mtime: number; size: number; etag: string };
    }
  | { state: 'missing' }
  | { state: 'too-large' };

interface GitWatchState {
  commonDir: string;
  currentRef?: string;
  disposed: boolean;
  gitDir: string;
  refsDigest: string;
  root: string;
  signature: string;
  tick: number;
  timer?: NodeJS.Timeout;
  upstreamRef?: string;
}

/** Owns bounded, Workspace-authorized Git reads and serialized mutations. */
export class GitManager {
  private readonly mutatingRepositories = new Set<string>();
  private readonly changeTimers = new Map<WorkspaceId, NodeJS.Timeout>();
  private readonly changeOrigins = new Map<WorkspaceId, GitChangedOrigin>();
  private readonly statusReads = new Map<WorkspaceId, Promise<ParsedGitStatus>>();
  private readonly events?: Pick<RuntimeEventBus, 'publish'>;
  private readonly watches = new Map<WorkspaceId, GitWatchState>();
  private readonly storage: RuntimeStorage;
  private readonly onRemoteRenamed?: (
    workspaceIds: readonly WorkspaceId[],
    changes: readonly GitRefChange[],
  ) => void;
  // Share the four-worker budget across overlapping viewport batches and workspaces.
  private divergenceWorkers = 0;
  private readonly divergenceWaiters: Array<() => void> = [];

  constructor(
    storage: RuntimeStorage,
    events?: Pick<RuntimeEventBus, 'publish'>,
    onRemoteRenamed?: (
      workspaceIds: readonly WorkspaceId[],
      changes: readonly GitRefChange[],
    ) => void,
  ) {
    this.storage = storage;
    this.events = events;
    this.onRemoteRenamed = onRemoteRenamed;
  }

  /** Returns the trusted Runtime-owned path for an available Git Workspace. */
  getWorkspacePath(workspaceId: WorkspaceId): string {
    return this.requireRoot(workspaceId);
  }

  /** Reads the current branch, upstream, operation and working tree groups. */
  async status(workspaceId: WorkspaceId) {
    const root = this.requireRoot(workspaceId);
    const parsed = await this.readStatus(workspaceId, root);
    this.updateWatchRefs(workspaceId, parsed.branch, parsed.upstream);
    const [operation, entries] = await Promise.all([
      this.readOperation(root),
      this.attachStatusLineStats(root, parsed.entries),
    ]);
    return GitStatusResultSchema.parse({
      ...parsed,
      entries,
      operation,
    });
  }

  /** Reads bounded path decorations without calculating line statistics. */
  async decorations(workspaceId: WorkspaceId) {
    const root = this.requireRoot(workspaceId);
    const parsed = await this.readStatus(workspaceId, root);
    this.updateWatchRefs(workspaceId, parsed.branch, parsed.upstream);
    return GitDecorationResultSchema.parse({
      entries: parsed.entries
        .slice(0, GIT_DECORATION_LIMIT)
        .map(({ path, previousPath, area, status }) => ({
          path,
          ...(previousPath ? { previousPath } : {}),
          area,
          status,
        })),
      didHitLimit: parsed.entries.length > GIT_DECORATION_LIMIT,
    });
  }

  /** Deduplicates concurrent porcelain scans without retaining settled results. */
  private readStatus(workspaceId: WorkspaceId, root: string): Promise<ParsedGitStatus> {
    const active = this.statusReads.get(workspaceId);
    if (active) return active;
    const request = this.git(root, [
      'status',
      '--porcelain=v2',
      '--branch',
      '-z',
      '--untracked-files=all',
    ])
      .then((output) => this.parseStatus(output.stdout))
      .finally(() => {
        if (this.statusReads.get(workspaceId) === request) this.statusReads.delete(workspaceId);
      });
    this.statusReads.set(workspaceId, request);
    return request;
  }

  /** Builds a bounded text-only change context for commit-message generation. */
  async commitMessageContext(
    workspaceId: WorkspaceId,
    scope: 'auto' | 'staged' | 'working-tree' = 'auto',
    signal?: AbortSignal,
  ): Promise<{
    source: 'staged' | 'working-tree';
    branch: string | null;
    summary: string;
    patch: string;
  }> {
    const root = this.requireRoot(workspaceId);
    signal?.throwIfAborted();
    const statusOutput = await this.git(
      root,
      ['status', '--porcelain=v2', '--branch', '-z', '--untracked-files=all'],
      GIT_TIMEOUT_MS,
      [],
      { signal },
    );
    const status = this.parseStatus(statusOutput.stdout);
    this.updateWatchRefs(workspaceId, status.branch, status.upstream);
    const hasStaged = status.entries.some(({ area }) => area === 'staged');
    const source = scope === 'auto' ? (hasStaged ? 'staged' : 'working-tree') : scope;
    if (source === 'staged' && !hasStaged)
      throw new HearthRuntimeError(
        'GIT_NO_STAGED_CHANGES',
        'Stage changes before generating a commit message.',
        true,
      );
    const baseline = status.head ?? GIT_EMPTY_TREE;
    const diffArguments =
      source === 'staged'
        ? ['diff', '--cached', '--patch', '--no-color', '--no-ext-diff']
        : ['diff', baseline, '--patch', '--no-color', '--no-ext-diff'];
    const summaryArguments =
      source === 'staged'
        ? ['diff', '--cached', '--name-status']
        : ['diff', baseline, '--name-status'];
    const [diff, statResult] = await Promise.all([
      this.git(root, diffArguments, GIT_TIMEOUT_MS, [], {
        signal,
        maxBuffer: COMMIT_CONTEXT_READ_LIMIT,
        allowTruncatedOutput: true,
      }),
      this.git(root, summaryArguments, GIT_TIMEOUT_MS, [], {
        signal,
        maxBuffer: COMMIT_CONTEXT_READ_LIMIT,
      }),
    ]);
    let patch = diff.didHitOutputLimit ? '' : diff.stdout;
    let summary = statResult.stdout;
    if (source === 'working-tree') {
      const canonicalRoot = await realpath(root);
      const untracked = status.entries.filter(({ area }) => area === 'untracked');
      summary += untracked.map(({ path }) => `\nA\t${path}`).join('');
      for (const entry of untracked) {
        signal?.throwIfAborted();
        if (Buffer.byteLength(patch, 'utf8') >= COMMIT_CONTEXT_READ_LIMIT) break;
        try {
          const path = await resolveContainedEntryPath(canonicalRoot, entry.path);
          const metadata = await stat(path);
          if (!metadata.isFile() || metadata.size > COMMIT_CONTEXT_FILE_LIMIT) continue;
          const content = await readFile(path, { signal });
          if (content.includes(0)) continue;
          patch += `\n\ndiff --git a/${entry.path} b/${entry.path}\nnew file mode 100644\n--- /dev/null\n+++ b/${entry.path}\n${content.toString('utf8')}`;
        } catch (error) {
          if (signal?.aborted) throw signal.reason;
          // A worktree entry can disappear between status collection and context reading.
        }
      }
    }
    summary = truncateUtf8(summary.trim(), COMMIT_CONTEXT_SUMMARY_LIMIT);
    if (!patch && !summary)
      throw new HearthRuntimeError(
        'GIT_NO_TEXT_CHANGES',
        'No text changes are available for commit-message generation.',
      );
    return {
      source,
      branch: status.branch,
      summary,
      patch,
    };
  }

  /** Compares HEAD and the complete working tree with one validated target. */
  async compare(workspaceId: WorkspaceId, target: string) {
    const root = this.requireRoot(workspaceId);
    const [targetHead, head, status] = await Promise.all([
      this.optionalCommitRef(root, target),
      this.optionalCommitRef(root, 'HEAD'),
      this.readStatus(workspaceId, root),
    ]);
    if (!targetHead || !head) return null;
    const [mergeBaseResult, counts] = await Promise.all([
      this.git(root, ['merge-base', '--', targetHead, head], GIT_TIMEOUT_MS, [1]),
      this.git(root, ['rev-list', '--left-right', '--count', `${targetHead}...${head}`]),
    ]);
    const mergeBase = mergeBaseResult.stdout.trim() || null;
    const baseline = mergeBase ?? targetHead;
    const untrackedPaths = status.entries
      .filter((entry) => entry.area === 'untracked')
      .map((entry) => entry.path);
    const [entries, stats, lineStats] = await Promise.all([
      this.readNameStatus(root, baseline, head, 'committed'),
      this.readNumstat(root, ['diff', '--numstat', '-z', '--find-renames', `${baseline}..${head}`]),
      this.readComparisonLineStats(root, baseline, untrackedPaths),
    ]);
    const [behind = 0, ahead = 0] = counts.stdout.trim().split(/\s+/).map(Number);
    return GitCompareResultSchema.parse({
      target,
      targetHead,
      mergeBase,
      ahead,
      behind,
      ...(lineStats ? { lineStats } : {}),
      entries: this.mergeLineStats(entries, stats),
    });
  }

  /** Resolves the selected history range and all selectable refs into one immutable query context. */
  async historyContext(workspaceId: WorkspaceId, inputSelection: GitHistorySelection) {
    const root = this.requireRoot(workspaceId);
    const selection = GitHistorySelectionSchema.parse(inputSelection);
    const refs = await this.listHistoryReferences(root);
    const head = await this.optionalGit(root, ['rev-parse', '--verify', 'HEAD']);
    if (!head) {
      return GitHistoryContextSchema.parse({
        scope: {
          mode: selection.mode,
          current: null,
          upstream: null,
          base: null,
          comparison: null,
          heads: [],
          refsDigest: selection.mode === 'all' ? this.historyRefsDigest(refs) : null,
        },
        refs,
        divergence: null,
      });
    }

    const branchName = await this.optionalGit(root, ['symbolic-ref', '--quiet', '--short', 'HEAD']);
    const current = branchName
      ? (refs.find((ref) => ref.fullName === `refs/heads/${branchName}`) ??
        this.createHistoryReference(`refs/heads/${branchName}`, branchName, 'local', head))
      : this.createHistoryReference(head, head.slice(0, 7), 'local', head);
    const upstreamName = await this.optionalGit(root, [
      'rev-parse',
      '--abbrev-ref',
      '--symbolic-full-name',
      '@{upstream}',
    ]);
    const upstream = upstreamName ? (this.findHistoryReference(refs, upstreamName) ?? null) : null;
    const base = branchName
      ? await this.resolveHistoryBase(root, branchName, refs, current, upstream)
      : null;
    const comparison =
      selection.mode === 'comparison' && selection.target
        ? await this.resolveHistoryReference(root, refs, selection.target)
        : null;

    let heads: GitHistoryReference[];
    let effectiveMode = selection.mode;
    if (selection.mode === 'comparison')
      heads = this.dedupeHistoryReferences([current, comparison]);
    else if (selection.mode === 'auto')
      heads = this.dedupeHistoryReferences([current, upstream, base]);
    else if (selection.mode === 'custom') {
      heads = this.dedupeHistoryReferences(
        selection.refs.map((ref) => this.findHistoryReference(refs, ref) ?? null),
      );
      if (heads.length === 0) {
        heads = this.dedupeHistoryReferences([current, upstream, base]);
        effectiveMode = 'auto';
      }
    } else heads = [];

    const divergenceRef =
      effectiveMode === 'comparison'
        ? comparison
        : upstream &&
            (effectiveMode === 'all' || heads.some((ref) => ref.fullName === upstream.fullName))
          ? upstream
          : null;
    let divergence: {
      ref: GitHistoryReference;
      mergeBase: string | null;
      ahead: number;
      behind: number;
    } | null = null;
    if (divergenceRef && divergenceRef.revision !== current.revision) {
      const [mergeBase, counts] = await Promise.all([
        this.optionalGit(root, ['merge-base', '--', divergenceRef.revision, current.revision]),
        this.git(root, [
          'rev-list',
          '--left-right',
          '--count',
          `${divergenceRef.revision}...${current.revision}`,
        ]),
      ]);
      const [behind = 0, ahead = 0] = counts.stdout.trim().split(/\s+/).map(Number);
      divergence = {
        ref: divergenceRef,
        mergeBase: mergeBase ?? null,
        ahead,
        behind,
      };
    }

    return GitHistoryContextSchema.parse({
      scope: {
        mode: effectiveMode,
        current,
        upstream,
        base,
        comparison: comparison?.revision === current.revision ? null : comparison,
        heads,
        refsDigest: selection.mode === 'all' ? this.historyRefsDigest(refs) : null,
      },
      refs,
      divergence,
    });
  }

  /** Loads one stable, bounded history page using filters bound to the opaque cursor. */
  async history(
    workspaceId: WorkspaceId,
    inputScope: GitHistoryScope,
    inputFilter: GitHistoryFilter,
    cursor?: string,
  ) {
    const root = this.requireRoot(workspaceId);
    const scope = await this.resolveHistoryScope(root, inputScope);
    const filter = GitHistoryFilterSchema.parse(inputFilter);
    const decoded = cursor ? this.decodeCursor(cursor) : undefined;
    const filterSignature = this.historyFilterSignature(filter);
    const scopeSignature = this.historyScopeSignature(scope);
    if (
      decoded &&
      (decoded.scopeSignature !== scopeSignature || decoded.filterSignature !== filterSignature)
    ) {
      throw new HearthRuntimeError(
        'INVALID_GIT_CURSOR',
        'The history cursor does not match this query.',
      );
    }
    const offset = decoded?.offset ?? 0;
    const hashQuery = /^[0-9a-f]{4,40}$/i.test(filter.query) ? filter.query : undefined;
    if (hashQuery) return this.readHashHistoryPage(root, scope, hashQuery, filter);

    const format = '%H%x00%P%x00%s%x00%B%x00%an%x00%ae%x00%aI%x00%cI%x00%D';
    const filterArgs = this.historyFilterArgs(filter);
    const scopeArgs = await this.historyScopeArgs(root, scope);
    const output = await this.git(root, [
      'log',
      '--topo-order',
      `--skip=${offset}`,
      `--max-count=${GIT_HISTORY_PAGE_SIZE + 1}`,
      '-z',
      `--format=${format}`,
      '--decorate=full',
      ...filterArgs,
      ...scopeArgs,
      '--',
    ]);
    const parsed = this.parseHistoryItems(output.stdout);
    const hasMore = parsed.length > GIT_HISTORY_PAGE_SIZE;
    const items = parsed.slice(0, GIT_HISTORY_PAGE_SIZE);
    return GitHistoryPageSchema.parse({
      snapshotScope: scope,
      items,
      nextCursor: hasMore
        ? this.encodeCursor({
            scopeSignature,
            offset: offset + items.length,
            filterSignature,
          })
        : null,
    });
  }

  /** Lists canonical author identities lazily for one immutable history snapshot. */
  async historyAuthors(workspaceId: WorkspaceId, inputScope: GitHistoryScope) {
    const root = this.requireRoot(workspaceId);
    const scope = await this.resolveHistoryScope(root, inputScope);
    const output = await this.git(root, [
      'shortlog',
      '-sne',
      ...(await this.historyScopeArgs(root, scope)),
      '--',
    ]);
    const authors = output.stdout.split(/\r?\n/).flatMap((line) => {
      const match = /^\s*(\d+)\s+(.+?)(?:\s+<([^>]*)>)?\s*$/.exec(line);
      if (!match || !match[3]) return [];
      return [
        {
          name: match[2] ?? '',
          email: match[3] ?? '',
          commitCount: Number(match[1]),
        },
      ];
    });
    return GitHistoryAuthorsResultSchema.parse({
      snapshotScope: scope,
      authors: authors.slice(0, 1_000),
      didHitLimit: authors.length > 1_000,
    });
  }

  /** Counts commits reachable from one immutable history snapshot without materializing commit metadata. */
  async historyCount(workspaceId: WorkspaceId, inputScope: GitHistoryScope) {
    const root = this.requireRoot(workspaceId);
    const scope = await this.resolveHistoryScope(root, inputScope);
    const output = await this.git(root, [
      'rev-list',
      '--count',
      ...(await this.historyScopeArgs(root, scope)),
      '--',
    ]);
    return GitHistoryCountResultSchema.parse({
      snapshotScope: scope,
      count: Number(output.stdout.trim()),
    });
  }

  /** Lists the files changed by one commit without reading their contents. */
  async commitFiles(workspaceId: WorkspaceId, commit: string) {
    const root = this.requireRoot(workspaceId);
    const commitOid = await this.verifyRef(root, commit);
    const parentOid = await this.resolveFirstParent(root, commitOid);
    const output = parentOid
      ? await this.git(root, [
          'diff',
          '--name-status',
          '--find-renames',
          '-r',
          '-z',
          parentOid,
          commitOid,
          '--',
        ])
      : await this.git(root, [
          'diff-tree',
          '--root',
          '--no-commit-id',
          '--name-status',
          '--find-renames',
          '-r',
          '-z',
          commitOid,
          '--',
        ]);
    const stats = await this.readNumstat(root, [
      'diff',
      '--numstat',
      '-z',
      '--find-renames',
      parentOid ?? GIT_EMPTY_TREE,
      commitOid,
      '--',
    ]);
    return this.parseNameStatus(output.stdout).map((entry) => ({
      path: entry.path,
      ...(entry.previousPath ? { previousPath: entry.previousPath } : {}),
      status: entry.status,
      ...stats.get(entry.path),
    }));
  }

  /** Lists local and remote refs with upstream divergence and worktree occupancy. */
  async branches(workspaceId: WorkspaceId, includeDivergence = true) {
    const root = this.requireRoot(workspaceId);
    const [refs, worktrees] = await Promise.all([
      this.git(root, [
        'for-each-ref',
        `--format=%(refname)%00%(refname:short)%00%(objectname)%00%(upstream:short)%00${includeDivergence ? '%(upstream:track,nobracket)' : ''}%00%(subject)%00%(HEAD)%1e`,
        'refs/heads',
        'refs/remotes',
      ]),
      this.git(root, ['worktree', 'list', '--porcelain']),
    ]);
    const occupied = this.parseOccupiedBranches(worktrees.stdout);
    return refs.stdout
      .split('\x1e')
      .map((record) => record.trimStart())
      .filter((record) => record.includes('\0'))
      .map((record) => {
        const [
          fullName = '',
          name = '',
          target = '',
          upstream = '',
          track = '',
          subject = '',
          head = '',
        ] = record.split('\0');
        const ahead = Number(/ahead (\d+)/.exec(track)?.[1] ?? 0);
        const behind = Number(/behind (\d+)/.exec(track)?.[1] ?? 0);
        const occupiedPath = occupied.get(fullName);
        const occupiedWorkspace = occupiedPath
          ? this.storage.findWorkspaceByPath(occupiedPath)
          : undefined;
        return GitBranchSchema.parse({
          name,
          fullName,
          kind: fullName.startsWith('refs/remotes/') ? 'remote' : 'local',
          current: head === '*',
          target: target || null,
          upstream: upstream || null,
          ahead: includeDivergence || !upstream ? ahead : null,
          behind: includeDivergence || !upstream ? behind : null,
          subject,
          checkedOutWorkspaceId: occupiedWorkspace?.id ?? null,
        });
      })
      .filter((branch) => !branch.fullName.endsWith('/HEAD'));
  }

  /** Reads only requested graph details, with immutable revisions and a shared concurrency limit. */
  async branchDivergence(input: GitBranchDivergenceInput): Promise<GitBranchDivergence[]> {
    const { workspaceId, refs } = GitBranchDivergenceInputSchema.parse(input);
    const root = this.requireRoot(workspaceId);
    return Promise.all(
      [...new Set(refs)].map(async (fullName) => {
        if (this.divergenceWorkers >= 4)
          await new Promise<void>((resolve) => this.divergenceWaiters.push(resolve));
        else this.divergenceWorkers += 1;
        try {
          const metadata = await this.git(root, [
            'for-each-ref',
            '--format=%(refname)%00%(objectname)%00%(upstream)',
            '--',
            fullName,
          ]);
          const record = metadata.stdout
            .split('\n')
            .map((line) => line.split('\0'))
            .find(([ref]) => ref === fullName);
          const target = record?.[1] || null;
          const upstreamTarget = record?.[2] ? await this.optionalCommitRef(root, record[2]) : null;
          if (!target || !upstreamTarget)
            return {
              fullName,
              target,
              upstreamTarget,
              ahead: null,
              behind: null,
              unavailable: true,
            };
          const result = await this.git(root, [
            'rev-list',
            '--left-right',
            '--count',
            `${target}...${upstreamTarget}`,
            '--',
          ]);
          const [ahead = 0, behind = 0] = result.stdout.trim().split(/\s+/).map(Number);
          return { fullName, target, upstreamTarget, ahead, behind, unavailable: false };
        } finally {
          const next = this.divergenceWaiters.shift();
          if (next) next();
          else this.divergenceWorkers -= 1;
        }
      }),
    );
  }

  /** Lists remote URLs, symbolic HEADs and remote branches. */
  async remotes(workspaceId: WorkspaceId) {
    const root = this.requireRoot(workspaceId);
    const [remoteNames, remoteUrls, remoteRefs] = await Promise.all([
      this.git(root, ['remote']),
      this.git(root, ['remote', '-v']),
      this.git(root, [
        'for-each-ref',
        '--format=%(refname:short)%00%(symref:short)',
        'refs/remotes',
      ]),
    ]);
    const names = remoteNames.stdout
      .split(/\r?\n/)
      .map((name) => name.trim())
      .filter(Boolean);
    const urls = new Map<string, { fetchUrl?: string; pushUrl?: string }>();
    for (const line of remoteUrls.stdout.split(/\r?\n/)) {
      const match = /^([^\t]+)\t(.*) \((fetch|push)\)$/.exec(line);
      if (!match?.[1] || !match[2] || !match[3]) continue;
      const current = urls.get(match[1]) ?? {};
      current[match[3] === 'fetch' ? 'fetchUrl' : 'pushUrl'] = match[2];
      urls.set(match[1], current);
    }
    const refs = remoteRefs.stdout
      .split(/\r?\n/)
      .map((record) => record.split('\0') as [string, string?]);
    return names.map((name) => {
      const prefix = `${name}/`;
      const remoteBranches = refs
        .filter(([ref]) => ref.startsWith(prefix) && ref !== `${name}/HEAD`)
        .map(([ref]) => ref.slice(prefix.length));
      const headRef = refs.find(([ref]) => ref === `${name}/HEAD`)?.[1];
      const remoteUrl = urls.get(name);
      return GitRemoteSchema.parse({
        name,
        fetchUrl: this.sanitizeRemoteUrl(remoteUrl?.fetchUrl ?? ''),
        pushUrl: this.sanitizeRemoteUrl(remoteUrl?.pushUrl ?? remoteUrl?.fetchUrl ?? ''),
        headBranch: headRef?.startsWith(prefix) ? headRef.slice(prefix.length) : null,
        branches: remoteBranches,
      });
    });
  }

  /** Reads two bounded textual snapshots for a typed Source Control diff. */
  async diff(workspaceId: WorkspaceId, source: Exclude<GitDiffSource, { kind: 'chat-activity' }>) {
    const root = this.requireRoot(workspaceId);
    const originalPath = source.previousPath ?? source.path;
    let original: DiffSnapshot;
    let modified: DiffSnapshot;
    if (source.kind === 'status') {
      if (source.area === 'staged') {
        original = await this.readGitBlob(root, `HEAD:${originalPath}`);
        modified = await this.readGitBlob(root, `:${source.path}`);
      } else if (source.area === 'conflict') {
        original = await this.readGitBlob(root, `:1:${source.path}`);
        modified = await this.readWorkingFile(root, source.path);
      } else {
        original =
          source.area === 'untracked'
            ? { state: 'content', content: Buffer.alloc(0) }
            : await this.readGitBlob(root, `:${originalPath}`);
        modified = await this.readWorkingFile(root, source.path);
      }
    } else if (source.kind === 'committed') {
      await this.verifyRef(root, source.target);
      const mergeBase = (
        await this.git(root, ['merge-base', '--', source.target, 'HEAD'], GIT_TIMEOUT_MS, [1])
      ).stdout.trim();
      const baseline = mergeBase || (await this.verifyRef(root, source.target));
      original = await this.readGitBlob(root, `${baseline}:${originalPath}`);
      modified = await this.readGitBlob(root, `HEAD:${source.path}`);
    } else {
      const commitOid = await this.verifyRef(root, source.commit);
      const parentOid = await this.resolveFirstParent(root, commitOid);
      original = parentOid
        ? await this.readGitBlob(root, `${parentOid}:${originalPath}`)
        : { state: 'content', content: Buffer.alloc(0) };
      modified = await this.readGitBlob(root, `${commitOid}:${source.path}`);
    }
    const includeWorkingBaseline = source.kind === 'status' && source.area === 'unstaged';
    return this.createDiffResult(source.path, original, modified, includeWorkingBaseline);
  }

  /** Exports native Git metadata without changing the index or applying the patch. */
  async exportPatch(input: GitExportPatchInput): Promise<GitExportPatchResult> {
    const root = this.requireRoot(input.workspaceId);
    const { source, collection } = input;
    if (source.kind === 'chat-activity') return { state: 'unavailable', reason: 'historical' };
    const flags = [
      '--binary',
      '--full-index',
      '--no-ext-diff',
      '--no-textconv',
      '--no-color',
      '--src-prefix=a/',
      '--dst-prefix=b/',
    ];
    const signal = AbortSignal.timeout(GIT_TIMEOUT_MS);
    const run = async (args: string[], allowed: number[] = []) =>
      (await this.git(root, args, GIT_TIMEOUT_MS, allowed, { maxBuffer: GIT_DIFF_LIMIT, signal }))
        .stdout;
    try {
      let patch = '';
      if (collection === 'uncommitted') {
        const status = await this.readStatus(input.workspaceId, root);
        if (status.entries.some((entry) => entry.area === 'conflict'))
          return { state: 'unavailable', reason: 'conflict' };
        patch = await run(['diff', ...flags, status.head ?? GIT_EMPTY_TREE, '--']);
        for (const entry of status.entries.filter((entry) => entry.area === 'untracked')) {
          patch += await run(['diff', '--no-index', ...flags, '--', '/dev/null', entry.path], [1]);
          if (Buffer.byteLength(patch) > GIT_DIFF_LIMIT)
            return { state: 'unavailable', reason: 'tooLarge' };
        }
      } else if (source.kind === 'commit') {
        const commit = await this.verifyRef(root, source.commit);
        const parent = await this.resolveFirstParent(root, commit);
        patch = await run([
          '--literal-pathspecs',
          'diff',
          ...flags,
          parent ?? GIT_EMPTY_TREE,
          commit,
          '--',
          ...(collection === 'commit' ? [] : [source.previousPath ?? source.path, source.path]),
        ]);
      } else if (source.kind === 'committed') {
        const target = await this.verifyRef(root, source.target);
        const base =
          (
            await this.git(root, ['merge-base', '--', target, 'HEAD'], GIT_TIMEOUT_MS, [1])
          ).stdout.trim() || target;
        patch = await run([
          '--literal-pathspecs',
          'diff',
          ...flags,
          base,
          'HEAD',
          '--',
          source.previousPath ?? source.path,
          source.path,
        ]);
      } else {
        if (source.area === 'conflict') return { state: 'unavailable', reason: 'conflict' };
        if (source.area === 'untracked')
          patch = await run(['diff', '--no-index', ...flags, '--', '/dev/null', source.path], [1]);
        else
          patch = await run([
            '--literal-pathspecs',
            'diff',
            ...flags,
            ...(source.area === 'staged' ? ['--cached'] : []),
            '--',
            source.previousPath ?? source.path,
            source.path,
          ]);
      }
      if (Buffer.byteLength(patch) > GIT_DIFF_LIMIT)
        return { state: 'unavailable', reason: 'tooLarge' };
      return patch.trim() ? { state: 'ready', patch } : { state: 'unavailable', reason: 'empty' };
    } catch (error) {
      return {
        state: 'unavailable',
        reason:
          error instanceof Error && /maxBuffer|buffer|limit/i.test(error.message)
            ? 'tooLarge'
            : 'failed',
      };
    }
  }

  /** Stages the whole worktree, or changes a bounded set of Workspace-relative paths. */
  change(input: GitChangeInput) {
    return this.mutate(input.workspaceId, async (root) => {
      if (input.action === 'stage-all') {
        await this.git(root, ['add', '-A']);
        return;
      }
      const paths = input.paths.map((path) => FileRelativePathSchema.parse(path));
      if (input.action === 'stage') await this.git(root, ['add', '--', ...paths]);
      else if (input.action === 'unstage') {
        const head = await this.optionalGit(root, ['rev-parse', '--verify', 'HEAD']);
        if (head) await this.git(root, ['restore', '--staged', '--', ...paths]);
        else await this.git(root, ['rm', '--cached', '--ignore-unmatch', '-r', '--', ...paths]);
      } else if (input.area === 'untracked') {
        await this.deleteUntrackedPaths(root, paths);
      } else await this.git(root, ['restore', '--worktree', '--', ...paths]);
    });
  }

  /** Creates a normal or amended commit after applying the explicit all/signoff flags. */
  commit(input: GitCommitInput) {
    return this.mutate(input.workspaceId, async (root) => {
      if (input.all) await this.git(root, ['add', '-A']);
      const args = ['commit', '-m', input.message];
      if (input.amend) args.push('--amend');
      if (input.signoff) args.push('--signoff');
      await this.git(root, args);
    });
  }

  /** Creates a lightweight or annotated tag at one verified commit. */
  createTag(input: GitTagCreateInput) {
    return this.mutate(input.workspaceId, async (root) => {
      try {
        await this.git(root, ['check-ref-format', `refs/tags/${input.name}`]);
      } catch {
        throw new HearthRuntimeError('INVALID_GIT_REF', 'The tag name is invalid.');
      }
      const commit = await this.verifyRef(root, input.commit);
      const annotation = input.message?.trim();
      const args = annotation
        ? ['tag', '-a', '-m', annotation, '--', input.name, commit]
        : ['tag', '--', input.name, commit];
      await this.git(root, args);
    });
  }

  /** Runs one validated local branch operation without force or automatic stash. */
  branch(input: GitBranchActionInput) {
    input = GitBranchActionInputSchema.parse(input);
    return this.mutate(input.workspaceId, async (root) => {
      if (
        ['set-upstream', 'unset-upstream', 'checkout-tracking', 'create', 'rename'].includes(
          input.action,
        )
      )
        await this.git(root, [
          'check-ref-format',
          `refs/heads/${input.action === 'rename' ? input.newName : input.branch}`,
        ]);
      if (input.action === 'set-upstream' || input.action === 'checkout-tracking') {
        if (!input.upstream.startsWith('refs/remotes/'))
          throw new HearthRuntimeError('INVALID_GIT_REF', 'Select a remote tracking branch.');
        await this.verifyRef(root, input.upstream);
        if (await this.optionalGit(root, ['symbolic-ref', '-q', input.upstream]))
          throw new HearthRuntimeError(
            'INVALID_GIT_REF',
            'Select a branch, not a symbolic remote HEAD.',
          );
        if (input.action === 'set-upstream') {
          await this.git(root, [
            'branch',
            `--set-upstream-to=${input.upstream}`,
            '--',
            input.branch,
          ]);
        } else {
          const existing = await this.optionalGit(root, [
            'show-ref',
            '--verify',
            `refs/heads/${input.branch}`,
          ]);
          if (existing) {
            const upstream = (
              await this.git(root, [
                'for-each-ref',
                '--format=%(upstream)',
                `refs/heads/${input.branch}`,
              ])
            ).stdout.trim();
            if (upstream !== input.upstream)
              throw new HearthRuntimeError(
                'GIT_OPERATION_FAILED',
                'A local branch with this name already exists. Choose another name.',
              );
            await this.git(root, ['switch', '--', input.branch]);
          } else await this.git(root, ['switch', '--track', '-c', input.branch, input.upstream]);
        }
      } else if (input.action === 'unset-upstream')
        await this.git(root, ['branch', '--unset-upstream', '--', input.branch]);
      else if (input.action === 'switch') await this.git(root, ['switch', '--', input.branch]);
      else if (input.action === 'create')
        await this.git(root, ['switch', '-c', input.branch, input.startPoint]);
      else if (input.action === 'rename')
        await this.git(root, ['branch', '-m', input.branch, input.newName]);
      else if (input.action === 'delete')
        await this.git(root, ['branch', '-d', '--', input.branch]);
      else if (input.action === 'merge')
        await this.git(root, ['merge', '--no-edit', '--', input.branch]);
      else await this.git(root, ['rebase', '--', input.branch]);
    });
  }

  /** Continues or aborts the operation explicitly identified by the current status. */
  recover(input: GitRecoveryInput) {
    return this.mutate(input.workspaceId, async (root) => {
      const current = await this.readOperation(root);
      if (current !== input.operation)
        throw new HearthRuntimeError(
          'GIT_OPERATION_CHANGED',
          'The active Git operation changed. Refresh and try again.',
        );
      const action = input.action === 'continue' ? '--continue' : '--abort';
      if (input.operation === 'merge' && input.action === 'continue')
        await this.git(root, ['commit', '--no-edit']);
      else await this.git(root, [input.operation, action]);
    });
  }

  /** Runs one remote operation with explicit publish and force-with-lease boundaries. */
  async remote(input: GitRemoteActionInput) {
    input = GitRemoteActionInputSchema.parse(input);
    const remoteResults: { remote: string; error?: string }[] = [];
    let remoteSummary: GitRemoteSummary | undefined;
    let remoteChange:
      | {
          workspaceIds: readonly WorkspaceId[];
          remote: string;
          newName: string | null;
          refs: GitRefChange[];
        }
      | undefined;
    const result = await this.mutate(input.workspaceId, async (root, workspaceIds) => {
      const measured = ['fetch', 'fetch-all', 'pull', 'fast-forward', 'sync'].includes(
        input.action,
      );
      const statistics = new GitRemoteStatistics(
        async (args) => (await this.git(root, args, 2000, [], { maxBuffer: 128 * 1024 })).stdout,
      );
      const before = measured ? await statistics.snapshot() : undefined;
      if (measured)
        remoteSummary = {
          action: input.action as GitRemoteSummary['action'],
          branch: (await this.optionalGit(root, ['symbolic-ref', '--short', 'HEAD']))?.trim(),
          upstream: (
            await this.optionalGit(root, ['rev-parse', '--abbrev-ref', '@{upstream}'])
          )?.trim(),
        };
      let phase: 'fetch' | 'pull' | 'push' =
        input.action === 'fetch' || input.action === 'fetch-all' ? 'fetch' : 'pull';
      try {
        const names = (await this.git(root, ['remote'])).stdout
          .trim()
          .split(/\r?\n/)
          .filter(Boolean);
        if (
          remoteSummary &&
          names.length === 0 &&
          (input.action === 'fetch' || input.action === 'fetch-all')
        ) {
          remoteSummary.remotes = [];
          remoteSummary.completed = true;
          return;
        }
        if (
          'remote' in input &&
          input.remote &&
          input.action !== 'add' &&
          !names.includes(input.remote)
        )
          throw new HearthRuntimeError(
            'GIT_OPERATION_FAILED',
            'The selected remote no longer exists. Refresh and try again.',
          );
        const fetchOne = async (remote: string) => {
          try {
            await this.git(root, ['fetch', '--prune', remote], GIT_REMOTE_TIMEOUT_MS);
            remoteResults.push({ remote });
          } catch (error) {
            remoteResults.push({
              remote,
              error: error instanceof Error ? error.message : 'Fetch failed.',
            });
          }
        };
        // Remote changes can also disambiguate local short names; preserve their full ref identity.
        const oldRefs =
          input.action === 'rename' || input.action === 'remove'
            ? (
                await this.git(root, [
                  'for-each-ref',
                  '--format=%(refname)%00%(refname:short)',
                  'refs/heads',
                  'refs/remotes',
                ])
              ).stdout
                .trim()
                .split('\n')
                .filter(Boolean)
                .map((line) => line.split('\0') as [string, string])
            : [];
        const remapRemote = async (remote: string, newName: string | null) => {
          const aliases = new Map(
            (
              await this.git(root, [
                'for-each-ref',
                '--format=%(refname)%00%(refname:short)',
                'refs/heads',
                'refs/remotes',
              ])
            ).stdout
              .trim()
              .split('\n')
              .filter(Boolean)
              .map((line) => line.split('\0') as [string, string]),
          );
          const refs: GitRefChange[] = oldRefs.flatMap(([fullName, shortName]) => {
            const prefix = `refs/remotes/${remote}/`;
            const moved = fullName.startsWith(prefix);
            const next = moved
              ? newName === null
                ? null
                : `refs/remotes/${newName}/${fullName.slice(prefix.length)}`
              : fullName;
            const nextShortName = next === null ? null : (aliases.get(next) ?? next);
            const changes: GitRefChange[] = [];
            if (next !== fullName) changes.push({ from: fullName, to: next });
            if (nextShortName !== shortName) {
              changes.push({ from: shortName, to: moved ? nextShortName : fullName });
            }
            return changes;
          });
          this.onRemoteRenamed?.(workspaceIds, refs);
          remoteChange = { workspaceIds, remote, newName, refs };
        };
        if (input.action === 'add') {
          await this.git(root, ['check-ref-format', `refs/remotes/${input.remote}/branch`]);
          await this.git(root, ['remote', 'add', input.remote, input.url]);
          if (input.fetch) await fetchOne(input.remote);
        } else if (input.action === 'edit') {
          if (input.url !== undefined)
            await this.git(root, ['remote', 'set-url', input.remote, input.url]);
          if (input.pushUrl === null)
            await this.git(
              root,
              ['config', '--unset-all', `remote.${input.remote}.pushurl`],
              GIT_TIMEOUT_MS,
              [5],
            );
          else if (input.pushUrl !== undefined)
            await this.git(root, [
              'config',
              '--replace-all',
              `remote.${input.remote}.pushurl`,
              input.pushUrl,
            ]);
        } else if (input.action === 'rename') {
          await this.git(root, ['check-ref-format', `refs/remotes/${input.newName}/branch`]);
          await this.git(root, ['remote', 'rename', input.remote, input.newName]);
          await remapRemote(input.remote, input.newName);
        } else if (input.action === 'remove') {
          await this.git(root, ['remote', 'remove', input.remote]);
          await remapRemote(input.remote, null);
        } else if (input.action === 'fetch-all') {
          for (const remote of names) await fetchOne(remote);
        } else if (input.action === 'delete-branch') {
          await this.git(root, ['check-ref-format', `refs/heads/${input.branch}`]);
          if (input.branch === 'HEAD')
            throw new HearthRuntimeError(
              'INVALID_GIT_REF',
              'The symbolic remote HEAD cannot be deleted.',
            );
          await this.git(
            root,
            ['push', input.remote, `:refs/heads/${input.branch}`],
            GIT_REMOTE_TIMEOUT_MS,
          );
        } else if (input.action === 'push-to') {
          await this.git(root, ['check-ref-format', `refs/heads/${input.branch}`]);
          if (!(await this.optionalGit(root, ['symbolic-ref', '-q', 'HEAD'])))
            throw new HearthRuntimeError(
              'GIT_OPERATION_FAILED',
              'Create a local branch before pushing.',
            );
          if (input.expectedSource) {
            const sourceBranch = (
              await this.git(root, ['symbolic-ref', '--short', 'HEAD'])
            ).stdout.trim();
            const sourceHead = (await this.git(root, ['rev-parse', 'HEAD'])).stdout.trim();
            if (
              sourceBranch !== input.expectedSource.branch ||
              sourceHead !== input.expectedSource.head
            )
              throw new HearthRuntimeError(
                'GIT_OPERATION_FAILED',
                'The source branch or commit changed. Reopen the publish form.',
              );
          }
          await this.git(
            root,
            [
              'push',
              ...(input.setUpstream && !input.expectedSource ? ['--set-upstream'] : []),
              input.remote,
              `${input.expectedSource?.head ?? 'HEAD'}:refs/heads/${input.branch}`,
            ],
            GIT_REMOTE_TIMEOUT_MS,
          );
          // A SHA refspec cannot set a local branch upstream through git push -u.
          if (input.setUpstream && input.expectedSource) {
            await this.git(root, [
              'config',
              `branch.${input.expectedSource.branch}.remote`,
              input.remote,
            ]);
            await this.git(root, [
              'config',
              `branch.${input.expectedSource.branch}.merge`,
              `refs/heads/${input.branch}`,
            ]);
          }
        } else {
          const target = input.remote && input.branch ? [input.remote, input.branch] : [];
          if (input.action === 'fetch')
            await this.git(
              root,
              ['fetch', '--prune', ...(input.remote ? [input.remote] : [])],
              GIT_REMOTE_TIMEOUT_MS,
            );
          else if (input.action === 'pull' || input.action === 'fast-forward') {
            await this.pull(root, target, input.action === 'fast-forward');
            Object.assign(remoteSummary!, await statistics.pull(before));
          } else if (input.action === 'sync') {
            await this.pull(root, target, false);
            Object.assign(remoteSummary!, await statistics.pull(before));
            phase = 'push';
            const pushed = await this.push(root, input, false, true);
            remoteSummary!.pushed = await statistics.pushed(pushed.stdout);
          } else await this.push(root, input, input.action === 'force-push');
        }
        if (remoteSummary && (input.action === 'fetch' || input.action === 'fetch-all')) {
          const targets =
            input.action === 'fetch-all'
              ? names
              : input.remote
                ? [input.remote]
                : [
                    (
                      await this.optionalGit(root, [
                        'config',
                        `branch.${remoteSummary.branch}.remote`,
                      ])
                    )?.trim() || (names.length === 1 ? names[0]! : 'origin'),
                  ].filter((name) => names.includes(name));
          remoteSummary.remotes =
            input.action === 'fetch-all' ? remoteResults : targets.map((remote) => ({ remote }));
          Object.assign(remoteSummary, await statistics.fetch(before, targets));
        }
        if (remoteSummary) remoteSummary.completed = true;
      } catch (error) {
        if (!remoteSummary) throw error;
        remoteSummary.failedPhase = phase;
        const conflicts = await this.optionalGit(root, [
          'diff',
          '--name-only',
          '--diff-filter=U',
          '-z',
        ]);
        if (conflicts !== undefined)
          remoteSummary.conflicts = conflicts.split('\0').filter(Boolean).length;
        throw new HearthRuntimeError(
          phase === 'push' ? 'GIT_SYNC_PUSH_FAILED' : 'GIT_REMOTE_OPERATION_FAILED',
          error instanceof Error ? error.message : String(error),
          false,
          undefined,
          { remoteSummary },
        );
      }
    }).catch((error) => {
      if (!remoteSummary?.completed) throw error;
      throw new HearthRuntimeError(
        'GIT_REMOTE_REFRESH_FAILED',
        error instanceof Error ? error.message : String(error),
        false,
        undefined,
        { remoteSummary },
      );
    });
    return GitMutationResultSchema.parse({
      ...result,
      remoteSummary,
      remoteChange,
      ...(remoteResults.length ? { remoteResults } : {}),
    });
  }

  /** Retains one shallow Git metadata poller for a visible Workspace consumer. */
  async watch(workspaceId: WorkspaceId): Promise<null> {
    if (this.watches.has(workspaceId)) return null;
    const root = await realpath(this.requireRoot(workspaceId));
    const [gitDirOutput, commonDirOutput] = await Promise.all([
      this.git(root, ['rev-parse', '--path-format=absolute', '--git-dir']),
      this.git(root, ['rev-parse', '--path-format=absolute', '--git-common-dir']),
    ]);
    const state: GitWatchState = {
      commonDir: resolve(root, commonDirOutput.stdout.trim()),
      disposed: false,
      gitDir: resolve(root, gitDirOutput.stdout.trim()),
      refsDigest: '',
      root,
      signature: '',
      tick: 0,
    };
    [state.signature, state.refsDigest] = await Promise.all([
      this.readGitMetadataSignature(state),
      this.readGitRefsDigest(state),
    ]);
    this.watches.set(workspaceId, state);
    this.scheduleWatchTick(workspaceId, state);
    return null;
  }

  /** Releases a Workspace Git metadata poller after its final consumer leaves. */
  async unwatch(workspaceId: WorkspaceId): Promise<null> {
    const state = this.watches.get(workspaceId);
    if (!state) return null;
    state.disposed = true;
    if (state.timer) clearTimeout(state.timer);
    this.watches.delete(workspaceId);
    return null;
  }

  /** Stops retained pollers and pending invalidation events during Runtime shutdown. */
  async close(): Promise<void> {
    for (const state of this.watches.values()) {
      state.disposed = true;
      if (state.timer) clearTimeout(state.timer);
    }
    for (const timer of this.changeTimers.values()) clearTimeout(timer);
    this.watches.clear();
    this.changeTimers.clear();
    this.changeOrigins.clear();
  }

  private requireRoot(workspaceId: WorkspaceId): string {
    assertLocalWorkspace(this.storage, workspaceId);
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace || workspace.availability !== 'available')
      throw new HearthRuntimeError('WORKSPACE_NOT_FOUND', 'The Workspace is unavailable.');
    const project = this.storage.getProject(workspace.projectId);
    if (project?.vcs !== 'git')
      throw new HearthRuntimeError(
        'NOT_GIT_REPOSITORY',
        'Source Control requires a Git repository.',
      );
    return workspace.path;
  }

  /** Removes only paths that are still untracked at the serialized Runtime boundary. */
  private async deleteUntrackedPaths(root: string, paths: readonly string[]): Promise<void> {
    const canonicalRoot = await realpath(root);
    const [tracked, freshStatus] = await Promise.all([
      this.git(root, ['ls-files', '-z', '--', ...paths]),
      this.git(root, ['status', '--porcelain=v2', '-z', '--untracked-files=all', '--', ...paths]),
    ]);
    if (tracked.stdout) {
      throw new HearthRuntimeError(
        'GIT_CHANGE_STALE',
        'One or more paths are no longer untracked. Refresh and try again.',
      );
    }
    const entries = this.parseStatus(freshStatus.stdout).entries;
    const includesPath = (entryPath: string, requestedPath: string): boolean =>
      entryPath === requestedPath || entryPath.startsWith(`${requestedPath}/`);
    const valid = paths.every((path) => {
      const matching = entries.filter((entry) => includesPath(entry.path, path));
      return matching.length > 0 && matching.every((entry) => entry.area === 'untracked');
    });
    if (!valid) {
      throw new HearthRuntimeError(
        'GIT_CHANGE_STALE',
        'One or more paths are no longer untracked. Refresh and try again.',
      );
    }
    await Promise.all(paths.map((path) => resolveContainedEntryPath(canonicalRoot, path)));
    await this.git(root, ['clean', '-f', '-d', '--', ...paths]);
  }

  /** Updates the exact mutable refs sampled by an active metadata poller. */
  private updateWatchRefs(
    workspaceId: WorkspaceId,
    branch: string | null,
    upstream: string | null,
  ): void {
    const state = this.watches.get(workspaceId);
    if (!state) return;
    const resolveRef = (prefix: string, name: string | null): string | undefined => {
      if (!name) return undefined;
      const candidate = resolve(state.commonDir, prefix, name);
      try {
        assertContainedPath(state.commonDir, candidate);
        return candidate;
      } catch {
        return undefined;
      }
    };
    state.currentRef = resolveRef('refs/heads', branch);
    state.upstreamRef = resolveRef('refs/remotes', upstream);
  }

  /** Samples low-churn Git metadata without recursively traversing object storage. */
  private async readGitMetadataSignature(state: GitWatchState): Promise<string> {
    const paths = [
      resolve(state.gitDir, 'HEAD'),
      resolve(state.gitDir, 'index'),
      resolve(state.gitDir, 'MERGE_HEAD'),
      resolve(state.gitDir, 'CHERRY_PICK_HEAD'),
      resolve(state.gitDir, 'REVERT_HEAD'),
      resolve(state.gitDir, 'rebase-merge'),
      resolve(state.gitDir, 'rebase-apply'),
      resolve(state.commonDir, 'packed-refs'),
      resolve(state.commonDir, 'config'),
      resolve(state.commonDir, 'logs/HEAD'),
      resolve(state.commonDir, 'refs/heads'),
      resolve(state.commonDir, 'refs/remotes'),
      resolve(state.commonDir, 'refs/tags'),
      state.currentRef,
      state.upstreamRef,
    ].filter((path): path is string => Boolean(path));
    const signatures = await Promise.all(
      paths.map(async (path) => {
        try {
          const metadata = await stat(path);
          return `${path}\0${metadata.mtimeMs}\0${metadata.ctimeMs}\0${metadata.size}\0${metadata.ino}`;
        } catch {
          return `${path}\0missing`;
        }
      }),
    );
    return createHash('sha256').update(signatures.join('\n')).digest('base64url');
  }

  /** Hashes ref names and object IDs so nested loose refs cannot remain stale indefinitely. */
  private async readGitRefsDigest(state: GitWatchState): Promise<string> {
    const result = await this.git(state.root, [
      'for-each-ref',
      '--format=%(objectname) %(refname)',
      'refs/heads',
      'refs/remotes',
      'refs/tags',
    ]);
    return createHash('sha256').update(result.stdout).digest('base64url');
  }

  /** Schedules one non-overlapping metadata sample and periodic complete refs digest. */
  private scheduleWatchTick(workspaceId: WorkspaceId, state: GitWatchState): void {
    state.timer = setTimeout(() => {
      void this.runWatchTick(workspaceId, state);
    }, GIT_WATCH_INTERVAL_MS);
    state.timer.unref?.();
  }

  /** Publishes changed metadata and confirms the complete refs namespace once per minute. */
  private async runWatchTick(workspaceId: WorkspaceId, state: GitWatchState): Promise<void> {
    try {
      const signature = await this.readGitMetadataSignature(state);
      if (state.disposed || this.watches.get(workspaceId) !== state) return;
      state.tick += 1;
      let refsChanged = false;
      if (state.tick % GIT_WATCH_REFS_DIGEST_TICKS === 0) {
        const refsDigest = await this.readGitRefsDigest(state);
        if (state.disposed || this.watches.get(workspaceId) !== state) return;
        refsChanged = refsDigest !== state.refsDigest;
        state.refsDigest = refsDigest;
      }
      if (signature !== state.signature || refsChanged) {
        state.signature = signature;
        this.scheduleChanged(workspaceId);
      }
    } catch {
      if (!state.disposed) this.scheduleChanged(workspaceId);
    } finally {
      if (!state.disposed && this.watches.get(workspaceId) === state)
        this.scheduleWatchTick(workspaceId, state);
    }
  }

  /** Coalesces Git invalidations before they cross the Runtime transport. */
  private scheduleChanged(workspaceId: WorkspaceId, origin: GitChangedOrigin = 'watch'): void {
    if (!this.events) return;
    const previous = this.changeTimers.get(workspaceId);
    if (previous) clearTimeout(previous);
    // Shared changes must survive coalescing with local mutation echoes, which Renderer may suppress.
    const pendingOrigin = this.changeOrigins.get(workspaceId);
    const combinedOrigin =
      pendingOrigin === 'repository' || origin === 'repository'
        ? 'repository'
        : pendingOrigin === 'mutation'
          ? pendingOrigin
          : origin;
    this.changeOrigins.set(workspaceId, combinedOrigin);
    const timer = setTimeout(() => {
      this.changeTimers.delete(workspaceId);
      const changedOrigin = this.changeOrigins.get(workspaceId) ?? origin;
      this.changeOrigins.delete(workspaceId);
      this.events?.publish({
        eventId: randomUUID(),
        type: 'git.changed',
        createdAt: new Date().toISOString(),
        workspaceId,
        origin: changedOrigin,
      });
    }, GIT_CHANGE_DEBOUNCE_MS);
    timer.unref?.();
    this.changeTimers.set(workspaceId, timer);
  }

  /** Detaches status scans that may have observed an earlier repository state. */
  private invalidateStatusRead(workspaceId: WorkspaceId): void {
    this.statusReads.delete(workspaceId);
  }

  /** Serializes mutations and reads their result behind pre- and post-mutation status barriers. */
  private async mutate(
    workspaceId: WorkspaceId,
    operation: (root: string, workspaceIds: readonly WorkspaceId[]) => Promise<void>,
  ) {
    const root = this.requireRoot(workspaceId);
    // Configuration and refs are shared by linked worktrees, so all writes share one lock.
    const commonDir = await realpath(
      (
        await this.git(root, ['rev-parse', '--path-format=absolute', '--git-common-dir'])
      ).stdout.trim(),
    );
    // Reject concurrent writes instead of queueing work that might outlive its caller's timeout.
    if (this.mutatingRepositories.has(commonDir))
      throw new HearthRuntimeError(
        'GIT_OPERATION_FAILED',
        'Another Git operation is running in this repository. Wait for it to finish and try again.',
      );
    this.mutatingRepositories.add(commonDir);
    const related = [workspaceId];
    this.invalidateStatusRead(workspaceId);
    try {
      const paths = new Set(
        (await this.git(root, ['worktree', 'list', '--porcelain', '-z'])).stdout
          .split('\0')
          .filter((record) => record.startsWith('worktree '))
          .map((record) => record.slice(9)),
      );
      // Match registered worktrees without spawning Git in every unrelated project.
      for (const project of this.storage.listProjects()) {
        for (const workspace of project.workspaces) {
          if (workspace.id === workspaceId || workspace.availability !== 'available') continue;
          try {
            if (paths.has(await realpath(this.requireRoot(workspace.id))))
              related.push(workspace.id);
          } catch {
            /* Ignore unavailable or remote workspaces. */
          }
        }
      }
      await operation(this.requireRoot(workspaceId), related);
      // Reads started during the write may be stale; the next scan is definitively post-mutation.
      this.invalidateStatusRead(workspaceId);
      return GitMutationResultSchema.parse({
        status: await this.status(workspaceId),
      });
    } finally {
      this.invalidateStatusRead(workspaceId);
      this.scheduleChanged(workspaceId, 'mutation');
      // Hidden workspaces retain cached data, but must refresh on their next activation.
      for (const id of related) {
        if (id === workspaceId) continue;
        this.invalidateStatusRead(id);
        this.scheduleChanged(id, 'repository');
      }
      this.mutatingRepositories.delete(commonDir);
    }
  }

  private async git(
    root: string,
    args: string[],
    timeout = GIT_TIMEOUT_MS,
    allowedExitCodes: readonly number[] = [],
    options: GitCommandOptions = {},
  ): Promise<GitCommandResult> {
    try {
      return await execFileAsync('git', ['-C', root, ...args], {
        encoding: 'utf8',
        maxBuffer: options.maxBuffer ?? GIT_OUTPUT_LIMIT,
        signal: options.signal,
        timeout,
        env: {
          ...process.env,
          // Suppress index refreshes from background reads; required mutation locks still apply.
          GIT_OPTIONAL_LOCKS: '0',
          GIT_TERMINAL_PROMPT: '0',
          GIT_EDITOR: 'true',
          GIT_SEQUENCE_EDITOR: 'true',
        },
      });
    } catch (error) {
      const value = error as {
        code?: number | string;
        message?: string;
        stderr?: string;
        stdout?: string;
      };
      if (options.signal?.aborted) throw options.signal.reason;
      if (typeof value.code === 'number' && allowedExitCodes.includes(value.code)) {
        return { stdout: value.stdout ?? '', stderr: value.stderr ?? '' };
      }
      if (options.allowTruncatedOutput && this.isMaxBufferError(error)) {
        return { stdout: value.stdout ?? '', stderr: value.stderr ?? '', didHitOutputLimit: true };
      }
      const raw = value.stderr || value.message || 'Git operation failed.';
      const sanitized = raw
        .replace(/([a-z][a-z0-9+.-]*:\/\/)[^\s/@:]+:[^\s/@]+@/gi, '$1')
        .replaceAll(root, '[workspace]')
        .trim();
      const safe = /reconcile divergent branches/i.test(sanitized)
        ? 'Git requires a strategy to reconcile divergent branches.'
        : sanitized || 'Git operation failed.';
      // Git reports lock failures at the start, but remote rejection summaries at the end.
      const message =
        safe.length > 1_000 ? `${safe.slice(0, 400)}\n...\n${safe.slice(-595)}` : safe;
      throw new HearthRuntimeError('GIT_OPERATION_FAILED', message);
    }
  }

  private async optionalGit(root: string, args: string[]): Promise<string | undefined> {
    try {
      return (await this.git(root, args)).stdout.trim() || undefined;
    } catch {
      return undefined;
    }
  }

  private async verifyRef(root: string, ref: string): Promise<string> {
    if (!ref || ref.startsWith('-') || ref.includes('\0'))
      throw new HearthRuntimeError('INVALID_GIT_REF', 'The Git ref is invalid.');
    const result = await this.git(root, [
      'rev-parse',
      '--verify',
      '--end-of-options',
      `${ref}^{commit}`,
    ]);
    return result.stdout.trim();
  }

  /** Resolves an optional comparison ref without treating an absent commit as an operational failure. */
  private async optionalCommitRef(root: string, ref: string): Promise<string | null> {
    if (!ref || ref.startsWith('-') || ref.includes('\0'))
      throw new HearthRuntimeError('INVALID_GIT_REF', 'The Git ref is invalid.');
    const result = await this.git(
      root,
      ['rev-parse', '--verify', '--quiet', '--end-of-options', `${ref}^{commit}`],
      GIT_TIMEOUT_MS,
      [1],
    );
    return result.stdout.trim() || null;
  }

  /** Removes URL user information and query fragments before remote metadata crosses the Runtime boundary. */
  private sanitizeRemoteUrl(value: string): string {
    return value.replace(/([a-z][a-z0-9+.-]*:\/\/)[^/@\s]+@/i, '$1').replace(/[?#].*$/, '');
  }

  private parseStatus(value: string): ParsedGitStatus {
    const records = value.split('\0');
    const entries: GitFileChange[] = [];
    let branch: string | null = null;
    let head: string | null = null;
    let upstream: string | null = null;
    let ahead = 0;
    let behind = 0;
    for (let index = 0; index < records.length; index += 1) {
      const record = records[index];
      if (!record) continue;
      if (record.startsWith('# branch.head '))
        branch = record.slice(14) === '(detached)' ? null : record.slice(14);
      else if (record.startsWith('# branch.oid '))
        head = record.slice(13) === '(initial)' ? null : record.slice(13);
      else if (record.startsWith('# branch.upstream ')) upstream = record.slice(18);
      else if (record.startsWith('# branch.ab ')) {
        const match = /\+(\d+) -(\d+)/.exec(record);
        ahead = Number(match?.[1] ?? 0);
        behind = Number(match?.[2] ?? 0);
      } else if (record.startsWith('? '))
        this.pushEntry(entries, 'untracked', record.slice(2), 'added');
      else if (record.startsWith('u '))
        this.pushEntry(entries, 'conflict', record.split(' ').slice(10).join(' '), 'unmerged');
      else if (record.startsWith('1 ') || record.startsWith('2 ')) {
        const parts = record.split(' ');
        const xy = parts[1] ?? '..';
        const pathIndex = record.startsWith('2 ') ? 9 : 8;
        const path = parts.slice(pathIndex).join(' ');
        const previousPath = record.startsWith('2 ') ? records[++index] : undefined;
        if (this.isConflict(xy))
          this.pushEntry(entries, 'conflict', path, 'unmerged', previousPath);
        else {
          if (xy[0] && xy[0] !== '.')
            this.pushEntry(entries, 'staged', path, this.mapStatus(xy[0]), previousPath);
          if (xy[1] && xy[1] !== '.')
            this.pushEntry(entries, 'unstaged', path, this.mapStatus(xy[1]), previousPath);
        }
      }
    }
    return {
      branch,
      head,
      upstream,
      ahead,
      behind,
      entries,
    };
  }

  private pushEntry(
    entries: GitFileChange[],
    area: GitFileArea,
    path: string,
    status: GitFileStatus,
    previousPath?: string,
  ): void {
    const parsedPath = FileRelativePathSchema.safeParse(path);
    if (!parsedPath.success || !parsedPath.data) return;
    const parsedPrevious = previousPath
      ? FileRelativePathSchema.safeParse(previousPath)
      : undefined;
    entries.push({
      path: parsedPath.data,
      area,
      status,
      ...(parsedPrevious?.success ? { previousPath: parsedPrevious.data } : {}),
    });
  }

  private isConflict(xy: string): boolean {
    return ['DD', 'AU', 'UD', 'UA', 'DU', 'AA', 'UU'].includes(xy);
  }

  private mapStatus(value: string): GitFileStatus {
    const statuses: Partial<Record<string, GitFileStatus>> = {
      A: 'added',
      M: 'modified',
      D: 'deleted',
      R: 'renamed',
      C: 'copied',
      T: 'type-changed',
      U: 'unmerged',
    };
    return statuses[value] ?? 'unknown';
  }

  /** Enriches complete status entries with staged, unstaged, and untracked line statistics. */
  private async attachStatusLineStats(
    root: string,
    entries: readonly GitFileChange[],
  ): Promise<GitFileChange[]> {
    if (entries.length === 0) return [];
    const hasStaged = entries.some((entry) => entry.area === 'staged');
    const hasUnstaged = entries.some((entry) => entry.area === 'unstaged');
    const untrackedPaths = entries
      .filter((entry) => entry.area === 'untracked')
      .map((entry) => entry.path);
    const [staged, unstaged, untracked] = await Promise.all([
      hasStaged
        ? this.readNumstat(root, ['diff', '--cached', '--numstat', '-z', '--find-renames', '--'])
        : Promise.resolve(new Map<string, GitLineStats>()),
      hasUnstaged
        ? this.readNumstat(root, ['diff', '--numstat', '-z', '--find-renames', '--'])
        : Promise.resolve(new Map<string, GitLineStats>()),
      this.readUntrackedLineStats(root, untrackedPaths),
    ]);
    return entries.map((entry) => {
      const stats =
        entry.area === 'staged'
          ? staged.get(entry.path)
          : entry.area === 'unstaged'
            ? unstaged.get(entry.path)
            : entry.area === 'untracked'
              ? untracked.get(entry.path)
              : undefined;
      return stats ? { ...entry, ...stats } : entry;
    });
  }

  /** Reads NUL-delimited numstat output and degrades to missing counts on Git failure. */
  private async readNumstat(root: string, args: string[]): Promise<Map<string, GitLineStats>> {
    return (await this.tryReadNumstat(root, args)) ?? new Map();
  }

  /** Reads NUL-delimited numstat output while preserving failure for aggregate comparisons. */
  private async tryReadNumstat(
    root: string,
    args: string[],
  ): Promise<Map<string, GitLineStats> | undefined> {
    try {
      return this.parseNumstat((await this.git(root, args)).stdout);
    } catch {
      return undefined;
    }
  }

  /** Parses ordinary and rename/copy numstat records while retaining the destination path. */
  private parseNumstat(value: string): Map<string, GitLineStats> {
    const records = value.split('\0');
    const result = new Map<string, GitLineStats>();
    for (let index = 0; index < records.length;) {
      const record = records[index++] ?? '';
      if (!record) continue;
      const firstTab = record.indexOf('\t');
      const secondTab = firstTab < 0 ? -1 : record.indexOf('\t', firstTab + 1);
      if (firstTab < 0 || secondTab < 0) continue;
      const additionsText = record.slice(0, firstTab);
      const deletionsText = record.slice(firstTab + 1, secondTab);
      let path = record.slice(secondTab + 1);
      if (!path) {
        index += 1;
        path = records[index++] ?? '';
      }
      const parsedPath = FileRelativePathSchema.safeParse(path);
      const additions = Number(additionsText);
      const deletions = Number(deletionsText);
      if (
        !parsedPath.success ||
        !parsedPath.data ||
        !Number.isInteger(additions) ||
        !Number.isInteger(deletions)
      )
        continue;
      result.set(parsedPath.data, { additions, deletions });
    }
    return result;
  }

  /** Counts small untracked text files with fixed per-refresh I/O and concurrency limits. */
  private async readUntrackedLineStats(
    root: string,
    paths: readonly string[],
  ): Promise<Map<string, GitLineStats>> {
    const result = new Map<string, GitLineStats>();
    let remainingBytes = GIT_UNTRACKED_STAT_TOTAL_LIMIT;
    for (
      let offset = 0;
      offset < paths.length && remainingBytes > 0;
      offset += GIT_UNTRACKED_STAT_CONCURRENCY
    ) {
      const chunk = paths.slice(offset, offset + GIT_UNTRACKED_STAT_CONCURRENCY);
      await Promise.all(
        chunk.map(async (path) => {
          let handle: Awaited<ReturnType<typeof open>> | undefined;
          try {
            handle = await open(resolve(root, path), 'r');
            const before = await handle.stat();
            if (
              !before.isFile() ||
              before.size > GIT_UNTRACKED_STAT_FILE_LIMIT ||
              before.size > remainingBytes
            )
              return;
            remainingBytes -= before.size;
            const content = Buffer.alloc(before.size);
            const { bytesRead } = await handle.read(content, 0, content.length, 0);
            const after = await handle.stat();
            if (
              bytesRead !== before.size ||
              after.size !== before.size ||
              after.mtimeMs !== before.mtimeMs
            )
              return;
            if (content.includes(0)) return;
            let additions = 0;
            for (const byte of content) if (byte === 10) additions += 1;
            if (content.length > 0 && content.at(-1) !== 10) additions += 1;
            result.set(path, { additions, deletions: 0 });
          } catch {
            // Missing and unreadable untracked files remain visible without speculative counts.
          } finally {
            await handle?.close().catch(() => undefined);
          }
        }),
      );
    }
    return result;
  }

  /** Counts the net text-line delta from the merge base through the current working tree. */
  private async readComparisonLineStats(
    root: string,
    mergeBase: string,
    untrackedPaths?: readonly string[],
  ): Promise<GitLineStats | undefined> {
    // Missing paths indicate that status was truncated, so a complete total cannot be represented.
    if (!untrackedPaths) return undefined;
    const [tracked, untracked] = await Promise.all([
      this.tryReadNumstat(root, ['diff', '--numstat', '-z', '--find-renames', mergeBase, '--']),
      this.readUntrackedLineStats(root, untrackedPaths),
    ]);
    if (!tracked) return undefined;
    let additions = 0;
    let deletions = 0;
    for (const stats of tracked.values()) {
      additions += stats.additions;
      deletions += stats.deletions;
    }
    for (const stats of untracked.values()) {
      additions += stats.additions;
      deletions += stats.deletions;
    }
    return { additions, deletions };
  }

  /** Joins line statistics onto file identities without changing their Git status ordering. */
  private mergeLineStats(
    entries: readonly GitFileChange[],
    stats: ReadonlyMap<string, GitLineStats>,
  ): GitFileChange[] {
    return entries.map((entry) => {
      const lineStats = stats.get(entry.path);
      return lineStats ? { ...entry, ...lineStats } : entry;
    });
  }

  private async readNameStatus(
    root: string,
    from: string,
    to: string,
    area: GitFileArea,
  ): Promise<GitFileChange[]> {
    const output = await this.git(root, [
      'diff',
      '--name-status',
      '-z',
      '--find-renames',
      `${from}..${to}`,
    ]);
    return this.parseNameStatus(output.stdout).map((entry) => ({
      ...entry,
      area,
    }));
  }

  private parseNameStatus(value: string): Array<Omit<GitFileChange, 'area'>> {
    const records = value.split('\0').filter(Boolean);
    const result: Array<Omit<GitFileChange, 'area'>> = [];
    for (let index = 0; index < records.length;) {
      const code = records[index++] ?? '';
      const status = this.mapStatus(code[0] ?? '');
      const previousPath =
        code.startsWith('R') || code.startsWith('C') ? records[index++] : undefined;
      const path = records[index++] ?? '';
      const parsed = FileRelativePathSchema.safeParse(path);
      if (parsed.success && parsed.data)
        result.push({
          path: parsed.data,
          status,
          ...(previousPath ? { previousPath } : {}),
        });
    }
    return result;
  }

  private parseOccupiedBranches(value: string): Map<string, string> {
    const result = new Map<string, string>();
    let path: string | undefined;
    for (const line of value.split(/\r?\n/)) {
      if (line.startsWith('worktree ')) path = line.slice(9);
      else if (line.startsWith('branch ') && path) result.set(line.slice(7), path);
      else if (!line) path = undefined;
    }
    return result;
  }

  private async readOperation(
    root: string,
  ): Promise<'none' | 'merge' | 'rebase' | 'cherry-pick' | 'revert' | 'unknown'> {
    if (await this.optionalGit(root, ['rev-parse', '-q', '--verify', 'MERGE_HEAD'])) return 'merge';
    if (await this.optionalGit(root, ['rev-parse', '-q', '--verify', 'CHERRY_PICK_HEAD']))
      return 'cherry-pick';
    if (await this.optionalGit(root, ['rev-parse', '-q', '--verify', 'REVERT_HEAD']))
      return 'revert';
    const gitDir = await this.optionalGit(root, ['rev-parse', '--git-dir']);
    if (gitDir) {
      const absolute = resolve(root, gitDir);
      if (
        existsSync(resolve(absolute, 'rebase-merge')) ||
        existsSync(resolve(absolute, 'rebase-apply'))
      )
        return 'rebase';
    }
    return 'none';
  }

  /** Resolves the first parent used by both commit file lists and file snapshots. */
  private async resolveFirstParent(root: string, commitOid: string): Promise<string | null> {
    const output = await this.git(root, ['rev-list', '--parents', '-n', '1', commitOid, '--']);
    const [resolvedCommit, firstParent] = output.stdout.trim().split(/\s+/);
    if (resolvedCommit !== commitOid) {
      throw new HearthRuntimeError(
        'GIT_OPERATION_FAILED',
        'Git returned an inconsistent commit parent record.',
      );
    }
    return firstParent || null;
  }

  /** Reads one Git blob only after checking its immutable object size. */
  private async readGitBlob(root: string, spec: string): Promise<DiffSnapshot> {
    const sizeText = await this.optionalGit(root, ['cat-file', '-s', spec]);
    if (sizeText === undefined) return { state: 'missing' };
    const size = Number(sizeText);
    if (!Number.isSafeInteger(size) || size < 0) {
      throw new HearthRuntimeError('GIT_OPERATION_FAILED', 'Git returned an invalid blob size.');
    }
    if (size > GIT_DIFF_LIMIT) return { state: 'too-large' };
    try {
      const result = await execFileAsync('git', ['-C', root, 'show', '--no-textconv', spec], {
        encoding: 'buffer',
        maxBuffer: GIT_DIFF_LIMIT + 1,
        timeout: GIT_TIMEOUT_MS,
      });
      const content = result.stdout as Buffer;
      return content.length > GIT_DIFF_LIMIT
        ? { state: 'too-large' }
        : { state: 'content', content };
    } catch (error) {
      if (this.isMaxBufferError(error)) return { state: 'too-large' };
      if ((await this.optionalGit(root, ['cat-file', '-s', spec])) === undefined)
        return { state: 'missing' };
      throw new HearthRuntimeError('GIT_OPERATION_FAILED', 'The Git blob could not be read.');
    }
  }

  /** Reads a stable bounded Workspace file without following a symbolic-link target. */
  private async readWorkingFile(root: string, path: string, retry = true): Promise<DiffSnapshot> {
    const canonicalRoot = await realpath(root);
    let filePath: string;
    try {
      filePath = await resolveContainedEntryPath(canonicalRoot, FileRelativePathSchema.parse(path));
    } catch (error) {
      if (this.isMissingPathError(error)) return { state: 'missing' };
      throw error;
    }

    let metadata: Awaited<ReturnType<typeof lstat>>;
    try {
      metadata = await lstat(filePath);
      if (metadata.isSymbolicLink()) {
        const target = await readlink(filePath, { encoding: 'buffer' });
        return target.length > GIT_DIFF_LIMIT
          ? { state: 'too-large' }
          : { state: 'content', content: target };
      }
    } catch (error) {
      if (this.isMissingPathError(error)) return { state: 'missing' };
      throw new HearthRuntimeError(
        'GIT_OPERATION_FAILED',
        'The working tree entry could not be read.',
      );
    }
    if (!metadata.isFile()) {
      throw new HearthRuntimeError(
        'GIT_OPERATION_FAILED',
        'The working tree entry is not a regular file.',
      );
    }
    if (metadata.size > GIT_DIFF_LIMIT) return { state: 'too-large' };

    let handle: Awaited<ReturnType<typeof open>> | undefined;
    try {
      const flags =
        process.platform === 'win32'
          ? constants.O_RDONLY
          : constants.O_RDONLY | constants.O_NOFOLLOW;
      handle = await open(filePath, flags);
      const opened = await handle.stat();
      const current = await lstat(filePath);
      if (
        current.isSymbolicLink() ||
        !opened.isFile() ||
        opened.dev !== current.dev ||
        opened.ino !== current.ino
      ) {
        if (retry) return this.readWorkingFile(root, path, false);
        throw new HearthRuntimeError(
          'GIT_OPERATION_FAILED',
          'The working tree file changed while it was being opened.',
        );
      }
      assertContainedPath(canonicalRoot, await realpath(filePath));
      if (opened.size > GIT_DIFF_LIMIT) return { state: 'too-large' };

      const content = Buffer.allocUnsafe(opened.size);
      const bytesRead =
        content.length === 0 ? 0 : (await handle.read(content, 0, content.length, 0)).bytesRead;
      const after = await handle.stat();
      const changed =
        bytesRead !== opened.size ||
        after.size !== opened.size ||
        after.mtimeMs !== opened.mtimeMs ||
        after.dev !== opened.dev ||
        after.ino !== opened.ino;
      if (changed) {
        if (retry) return this.readWorkingFile(root, path, false);
        throw new HearthRuntimeError(
          'GIT_OPERATION_FAILED',
          'The working tree file changed while it was being read.',
        );
      }
      return {
        state: 'content',
        content,
        baseline: {
          mtime: after.mtimeMs,
          size: after.size,
          etag: fileEtag(after.mtimeMs, after.size),
        },
      };
    } catch (error) {
      if (error instanceof HearthRuntimeError) throw error;
      if (this.isMissingPathError(error)) return { state: 'missing' };
      if (retry && (error as NodeJS.ErrnoException)?.code === 'ELOOP')
        return this.readWorkingFile(root, path, false);
      throw new HearthRuntimeError(
        'GIT_OPERATION_FAILED',
        'The working tree file could not be read.',
      );
    } finally {
      await handle?.close().catch(() => undefined);
    }
  }

  /** Converts explicit snapshot states into the public bounded diff result. */
  private createDiffResult(
    path: string,
    original: DiffSnapshot,
    modified: DiffSnapshot,
    includeWorkingBaseline = false,
  ) {
    if (original.state === 'too-large' || modified.state === 'too-large') {
      return GitDiffResultSchema.parse({ path, state: 'too-large' });
    }
    if (original.state === 'missing' && modified.state === 'missing') {
      return GitDiffResultSchema.parse({ path, state: 'missing' });
    }
    const left = original.state === 'content' ? original.content : Buffer.alloc(0);
    const right = modified.state === 'content' ? modified.content : Buffer.alloc(0);
    if (left.length + right.length > GIT_DIFF_LIMIT)
      return GitDiffResultSchema.parse({ path, state: 'too-large' });
    if (left.includes(0) || right.includes(0))
      return GitDiffResultSchema.parse({ path, state: 'binary' });
    const modifiedBaseline = includeWorkingBaseline
      ? modified.state === 'missing'
        ? { kind: 'missing' as const }
        : modified.baseline
          ? { kind: 'existing' as const, ...modified.baseline }
          : undefined
      : undefined;
    return GitDiffResultSchema.parse({
      path,
      state: 'text',
      original: left.toString('utf8'),
      modified: right.toString('utf8'),
      modifiedBaseline,
    });
  }

  /** Identifies Node child-process output overflow without conflating other Git failures. */
  private isMaxBufferError(error: unknown): boolean {
    const value = error as { code?: unknown; message?: unknown };
    return (
      value.code === 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER' ||
      value.code === 'ENOBUFS' ||
      (typeof value.message === 'string' && /maxBuffer/i.test(value.message))
    );
  }

  /** Recognizes only an absent path as a missing diff side. */
  private isMissingPathError(error: unknown): boolean {
    return (error as NodeJS.ErrnoException)?.code === 'ENOENT';
  }

  /** Lists concrete commit refs while excluding symbolic aliases that duplicate remote branches. */
  private async listHistoryReferences(root: string): Promise<GitHistoryReference[]> {
    const output = await this.git(root, [
      'for-each-ref',
      '--format=%(refname)%00%(refname:short)%00%(objectname)%00%(*objectname)%00%(symref)%1e',
      'refs/heads',
      'refs/remotes',
      'refs/tags',
    ]);
    const refs: GitHistoryReference[] = [];
    for (const record of output.stdout.split('\x1e')) {
      if (!record.trim()) continue;
      const [
        fullName = '',
        name = '',
        objectName = '',
        peeledObjectName = '',
        symbolicTarget = '',
      ] = record.trimStart().split('\0');
      if (!fullName || symbolicTarget) continue;
      const kind = fullName.startsWith('refs/heads/')
        ? 'local'
        : fullName.startsWith('refs/remotes/')
          ? 'remote'
          : 'tag';
      const revision = peeledObjectName || objectName;
      if (!revision) continue;
      refs.push(this.createHistoryReference(fullName, name, kind, revision));
    }
    return refs.toSorted((left, right) => {
      const rank = (ref: GitHistoryReference): number =>
        ref.kind === 'local' ? 0 : ref.kind === 'remote' ? 1 : 2;
      return rank(left) - rank(right) || left.fullName.localeCompare(right.fullName);
    });
  }

  /** Creates one normalized history reference without exposing mutable Git objects. */
  private createHistoryReference(
    fullName: string,
    name: string,
    kind: GitHistoryReference['kind'],
    revision: string,
  ): GitHistoryReference {
    return { fullName, name, kind, revision };
  }

  /** Finds a reference by canonical or display name. */
  private findHistoryReference(
    refs: readonly GitHistoryReference[],
    value: string,
  ): GitHistoryReference | undefined {
    return refs.find((ref) => ref.fullName === value || ref.name === value);
  }

  /** Resolves a user-selected ref to a concrete commit even when it is not decorated. */
  private async resolveHistoryReference(
    root: string,
    refs: readonly GitHistoryReference[],
    value: string,
  ): Promise<GitHistoryReference> {
    const known = this.findHistoryReference(refs, value);
    if (known) return known;
    const revision = await this.verifyRef(root, value);
    const kind = value.startsWith('refs/tags/')
      ? 'tag'
      : value.startsWith('refs/remotes/')
        ? 'remote'
        : 'local';
    return this.createHistoryReference(
      value,
      value.replace(/^refs\/(?:heads|remotes|tags)\//, ''),
      kind,
      revision,
    );
  }

  /** Infers the branch base from creation history and then the remote default branch. */
  private async resolveHistoryBase(
    root: string,
    branchName: string,
    refs: readonly GitHistoryReference[],
    current: GitHistoryReference,
    upstream: GitHistoryReference | null,
  ): Promise<GitHistoryReference | null> {
    const reflog = await this.optionalGit(root, [
      'reflog',
      'show',
      '--format=%gs',
      '-n',
      '32',
      `refs/heads/${branchName}`,
    ]);
    const source = reflog
      ?.split(/\r?\n/)
      .map((line) => /^branch: Created from (.+)$/.exec(line)?.[1])
      .find(Boolean);
    let candidate =
      source && source !== 'HEAD' ? this.findHistoryReference(refs, source) : undefined;
    if (candidate?.kind === 'local') {
      const candidateUpstream = await this.optionalGit(root, [
        'rev-parse',
        '--abbrev-ref',
        '--symbolic-full-name',
        `${candidate.name}@{upstream}`,
      ]);
      candidate = candidateUpstream
        ? this.findHistoryReference(refs, candidateUpstream)
        : candidate;
    }
    if (!candidate || candidate.kind === 'local') {
      const originDefault = await this.optionalGit(root, [
        'symbolic-ref',
        '--quiet',
        'refs/remotes/origin/HEAD',
      ]);
      const anyDefault =
        originDefault ??
        (
          await this.optionalGit(root, [
            'for-each-ref',
            '--format=%(symref)',
            'refs/remotes/*/HEAD',
          ])
        )
          ?.split(/\r?\n/)
          .find(Boolean);
      candidate = anyDefault ? this.findHistoryReference(refs, anyDefault) : candidate;
    }
    if (
      !candidate ||
      candidate.revision === current.revision ||
      candidate.fullName === upstream?.fullName
    )
      return null;
    return candidate;
  }

  /** Removes missing and duplicate revisions while retaining semantic priority. */
  private dedupeHistoryReferences(
    refs: readonly (GitHistoryReference | null)[],
  ): GitHistoryReference[] {
    const seen = new Set<string>();
    return refs.flatMap((ref) => {
      if (!ref || seen.has(ref.revision)) return [];
      seen.add(ref.revision);
      return [ref];
    });
  }

  /** Hashes the complete concrete ref set so all-history pagination detects moving refs. */
  private historyRefsDigest(refs: readonly GitHistoryReference[]): string {
    return createHash('sha256')
      .update(refs.map((ref) => `${ref.fullName}\0${ref.revision}`).join('\n'))
      .digest('base64url');
  }

  /** Rejects a stale all-history scope before offsets can skip changed commits. */
  private async assertHistoryRefsDigest(root: string, scope: GitHistoryScope): Promise<void> {
    const digest = this.historyRefsDigest(await this.listHistoryReferences(root));
    if (!scope.refsDigest || digest !== scope.refsDigest) {
      throw new HearthRuntimeError(
        'INVALID_GIT_HISTORY_SCOPE',
        'The history range changed. Refresh and try again.',
        true,
      );
    }
  }

  /** Parses the bounded NUL-delimited history format into transport-safe commit records. */
  private parseHistoryItems(value: string): GitHistoryItem[] {
    const fields = value.split('\0');
    const items: GitHistoryItem[] = [];
    for (let index = 0; index + 8 < fields.length; index += 9) {
      const [
        id = '',
        parents = '',
        subject = '',
        message = '',
        author = '',
        authorEmail = '',
        authoredAt = '',
        committedAt = '',
        decorations = '',
      ] = fields.slice(index, index + 9);
      if (!id) continue;
      items.push({
        id,
        parentIds: parents ? parents.split(' ') : [],
        subject,
        message: message.replace(/\n+$/, ''),
        author,
        authorEmail,
        authoredAt,
        committedAt,
        refs: this.parseHistoryRefs(decorations),
      });
    }
    return items;
  }

  /** Converts full Git decorations into stable branch, remote, and tag identities. */
  private parseHistoryRefs(value: string): GitHistoryItem['refs'] {
    const refs: GitHistoryItem['refs'] = [];
    for (const rawDecoration of value.split(',')) {
      const decoration = rawDecoration.trim();
      const isHead = decoration.startsWith('HEAD -> ');
      const fullName = isHead
        ? decoration.slice('HEAD -> '.length)
        : decoration.replace(/^tag:\s*/, '');
      if (GIT_REMOTE_HEAD_DECORATION.test(fullName)) continue;
      if (fullName.startsWith('refs/heads/')) {
        refs.push({
          fullName,
          name: fullName.slice('refs/heads/'.length),
          kind: 'local',
          isHead,
        });
      } else if (fullName.startsWith('refs/remotes/')) {
        refs.push({
          fullName,
          name: fullName.slice('refs/remotes/'.length),
          kind: 'remote',
          isHead: false,
        });
      } else if (fullName.startsWith('refs/tags/')) {
        refs.push({
          fullName,
          name: fullName.slice('refs/tags/'.length),
          kind: 'tag',
          isHead: false,
        });
      }
    }
    return refs;
  }

  /** Produces Git-native message, author, and commit-date filters without shell interpolation. */
  private historyFilterArgs(filter: GitHistoryFilter): string[] {
    const args: string[] = [];
    if (filter.query)
      args.push('--regexp-ignore-case', '--fixed-strings', `--grep=${filter.query}`);
    for (const email of filter.authorEmails) args.push(`--author=<${email}>`);
    if (filter.after) args.push(`--since=${filter.after}`);
    if (filter.before) args.push(`--until=${filter.before}`);
    return args;
  }

  /** Resolves a hash-prefix search only when the commit belongs to the requested snapshot history. */
  private async readHashHistoryPage(
    root: string,
    scope: GitHistoryScope,
    query: string,
    filter: GitHistoryFilter,
  ) {
    const commit = await this.optionalGit(root, [
      'rev-parse',
      '--verify',
      '--end-of-options',
      `${query}^{commit}`,
    ]);
    if (!commit)
      return GitHistoryPageSchema.parse({
        snapshotScope: scope,
        items: [],
        nextCursor: null,
      });
    let belongsToScope = false;
    if (scope.mode === 'all') {
      await this.assertHistoryRefsDigest(root, scope);
      belongsToScope = Boolean(
        await this.optionalGit(root, [
          'for-each-ref',
          `--contains=${commit}`,
          '--format=%(refname)',
          'refs/heads',
          'refs/remotes',
          'refs/tags',
        ]),
      );
    } else {
      for (const head of scope.heads) {
        try {
          await this.git(root, ['merge-base', '--is-ancestor', commit, head.revision]);
          belongsToScope = true;
          break;
        } catch {
          /* Continue until one scope head contains the commit. */
        }
      }
    }
    if (!belongsToScope)
      return GitHistoryPageSchema.parse({
        snapshotScope: scope,
        items: [],
        nextCursor: null,
      });
    const format = '%H%x00%P%x00%s%x00%B%x00%an%x00%ae%x00%aI%x00%cI%x00%D';
    const output = await this.git(root, [
      'show',
      '-s',
      '-z',
      `--format=${format}`,
      '--decorate=full',
      commit,
      '--',
    ]);
    const item = this.parseHistoryItems(output.stdout)[0];
    const timestamp = item ? Date.parse(item.committedAt) : Number.NaN;
    const authorMatches =
      !item ||
      filter.authorEmails.length === 0 ||
      filter.authorEmails.some((email) => email.toLowerCase() === item.authorEmail.toLowerCase());
    const dateMatches =
      !item ||
      ((!filter.after || timestamp >= Date.parse(filter.after)) &&
        (!filter.before || timestamp < Date.parse(filter.before)));
    return GitHistoryPageSchema.parse({
      snapshotScope: scope,
      items: item && authorMatches && dateMatches ? [item] : [],
      nextCursor: null,
    });
  }

  /** Hashes normalized filters so an opaque cursor cannot be reused with another query. */
  private historyFilterSignature(filter: GitHistoryFilter): string {
    return createHash('sha256')
      .update(
        JSON.stringify({
          query: filter.query.toLowerCase(),
          authorEmails: [...filter.authorEmails].map((email) => email.toLowerCase()).sort(),
          after: filter.after ?? null,
          before: filter.before ?? null,
        }),
      )
      .digest('base64url');
  }

  /** Revalidates immutable commit revisions and the all-refs snapshot before reading history. */
  private async resolveHistoryScope(
    root: string,
    input: GitHistoryScope,
  ): Promise<GitHistoryScope> {
    const parsed = GitHistoryScopeSchema.parse(input);
    if (parsed.mode === 'all') {
      await this.assertHistoryRefsDigest(root, parsed);
      return parsed;
    }
    for (const head of parsed.heads) {
      const revision = await this.verifyRef(root, head.revision);
      if (revision !== head.revision)
        throw new HearthRuntimeError(
          'INVALID_GIT_HISTORY_SCOPE',
          'The history range changed. Refresh and try again.',
          true,
        );
    }
    return parsed;
  }

  /** Returns compact Git arguments for one validated history scope. */
  private async historyScopeArgs(root: string, scope: GitHistoryScope): Promise<string[]> {
    if (scope.mode === 'all') {
      await this.assertHistoryRefsDigest(root, scope);
      return ['--all'];
    }
    return scope.heads.map((head) => head.revision);
  }

  /** Produces a stable signature without placing the complete scope inside each pagination cursor. */
  private historyScopeSignature(scope: GitHistoryScope): string {
    return createHash('sha256').update(JSON.stringify(scope)).digest('base64url');
  }

  private encodeCursor(value: HistoryCursor): string {
    return Buffer.from(JSON.stringify(value)).toString('base64url');
  }

  private decodeCursor(value: string): HistoryCursor {
    try {
      const parsed = JSON.parse(
        Buffer.from(value, 'base64url').toString('utf8'),
      ) as Partial<HistoryCursor>;
      if (
        typeof parsed.scopeSignature !== 'string' ||
        typeof parsed.filterSignature !== 'string' ||
        !Number.isInteger(parsed.offset) ||
        (parsed.offset ?? -1) < 0
      )
        throw new Error();
      return {
        scopeSignature: parsed.scopeSignature,
        offset: parsed.offset as number,
        filterSignature: parsed.filterSignature,
      };
    } catch {
      throw new HearthRuntimeError('INVALID_GIT_CURSOR', 'The history cursor is invalid.');
    }
  }

  private async pull(root: string, target: string[], fastForward: boolean): Promise<void> {
    const args = ['pull', ...(fastForward ? ['--ff-only'] : []), ...target];
    try {
      await this.git(root, args, GIT_REMOTE_TIMEOUT_MS);
    } catch (error) {
      if (
        !fastForward &&
        error instanceof HearthRuntimeError &&
        /reconcile divergent branches|requires a strategy/i.test(error.message)
      ) {
        await this.git(root, ['pull', '--no-rebase', ...target], GIT_REMOTE_TIMEOUT_MS);
      } else throw error;
    }
  }

  private async push(
    root: string,
    input: Extract<
      GitRemoteActionInput,
      { action: 'fetch' | 'pull' | 'fast-forward' | 'push' | 'force-push' | 'sync' | 'publish' }
    >,
    force: boolean,
    porcelain = false,
  ): Promise<GitCommandResult> {
    const args = [
      'push',
      ...(porcelain ? ['--porcelain'] : []),
      ...(force ? ['--force-with-lease'] : []),
    ];
    if (input.remote && input.branch)
      args.push('--set-upstream', input.remote, `HEAD:${input.branch}`);
    else if (input.action === 'publish') {
      const remotes = (await this.git(root, ['remote'])).stdout
        .trim()
        .split(/\r?\n/)
        .filter(Boolean);
      const remote = input.remote ?? (remotes.length === 1 ? remotes[0] : undefined);
      if (!remote || !remotes.includes(remote))
        throw new HearthRuntimeError(
          'GIT_OPERATION_FAILED',
          'Select an available remote before publishing this branch.',
        );
      args.push('--set-upstream', remote, 'HEAD');
    }
    return this.git(root, args, GIT_REMOTE_TIMEOUT_MS);
  }
}

export function truncateUtf8(value: string, maximumBytes: number): string {
  const buffer = Buffer.from(value, 'utf8');
  if (buffer.byteLength <= maximumBytes) return value;
  return buffer
    .subarray(0, maximumBytes)
    .toString('utf8')
    .replace(/\uFFFD$/, '');
}
