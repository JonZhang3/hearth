import { dirname, extname, isAbsolute, relative, resolve, sep } from 'node:path';

import type {
  NativeFileTarget,
  TerminalLinkTarget,
  TerminalResolveLinkTargetParams,
  TerminalSessionId,
  WorkspaceId,
} from '@hearth/contracts';

type ResolvedTerminalLinkTarget = Extract<TerminalLinkTarget, { status: 'resolved' }>;

export interface TerminalApplicationIdentity<TIcon> {
  readonly name: string;
  readonly icon?: TIcon;
}

export interface TerminalLinkTargetMetadata {
  readonly absolutePath: string;
  readonly kind: 'file' | 'directory';
  readonly device: number;
  readonly inode: number;
  readonly mode: number;
}

export type TerminalLinkConfirmation<TIcon> =
  | {
      readonly kind: 'authorize-directory';
      readonly directoryPath: string;
      readonly targetPath: string;
    }
  | {
      readonly kind: 'open-executable';
      readonly targetPath: string;
      readonly directoryPath?: string;
    }
  | {
      readonly kind: 'open-application';
      readonly targetPath: string;
      readonly applicationName: string;
      readonly applicationIcon?: TIcon;
      readonly directoryPath?: string;
    };

export interface TerminalLinkAccessDependencies<TIcon> {
  readonly platform: NodeJS.Platform;
  resolveTarget(params: TerminalResolveLinkTargetParams): Promise<TerminalLinkTarget>;
  resolveWorkspaceTarget(workspaceId: WorkspaceId, relativePath: string): Promise<NativeFileTarget>;
  inspectTarget(absolutePath: string): Promise<TerminalLinkTargetMetadata>;
  describeApplication(
    target: TerminalLinkTargetMetadata,
  ): Promise<TerminalApplicationIdentity<TIcon> | undefined>;
  confirm(request: TerminalLinkConfirmation<TIcon>): Promise<boolean>;
  openPath(absolutePath: string): Promise<string>;
}

const WINDOWS_EXECUTABLE_EXTENSIONS = new Set([
  '.bat',
  '.cmd',
  '.com',
  '.exe',
  '.lnk',
  '.msi',
  '.msix',
  '.ps1',
  '.scr',
]);

/** Owns short-lived native path grants without exposing an authorization primitive to Renderer. */
export class TerminalLinkAccessController<TIcon> {
  private readonly authorizedRoots = new Map<TerminalSessionId, Set<string>>();
  private readonly pendingConfirmations = new Map<string, Promise<boolean>>();
  private confirmationQueue = Promise.resolve();

  constructor(private readonly dependencies: TerminalLinkAccessDependencies<TIcon>) {}

  /** Resolves, authorizes, revalidates, and opens one local Terminal link target. */
  async open(params: TerminalResolveLinkTargetParams): Promise<'opened' | 'cancelled'> {
    const initial = await this.requireResolvedTarget(params);
    const initialTarget = await this.inspectResolvedTarget(initial);
    const application = await this.dependencies.describeApplication(initialTarget);
    const highRisk =
      Boolean(application) || isExecutableTarget(initialTarget, this.dependencies.platform);
    let authorizationRootToCommit: string | undefined;

    if (initial.scope === 'external') {
      const authorizationRoot = authorizationRootFor(initialTarget);
      const authorized = this.isAuthorized(params.sessionId, initialTarget.absolutePath);
      if (!authorized) {
        const confirmed = await this.confirmOnce(
          confirmationKey(
            params.sessionId,
            authorizationRoot,
            highRisk ? initialTarget.absolutePath : undefined,
          ),
          application
            ? {
                kind: 'open-application',
                targetPath: initialTarget.absolutePath,
                applicationName: application.name,
                ...(application.icon === undefined ? {} : { applicationIcon: application.icon }),
                directoryPath: authorizationRoot,
              }
            : highRisk
              ? {
                  kind: 'open-executable',
                  targetPath: initialTarget.absolutePath,
                  directoryPath: authorizationRoot,
                }
              : {
                  kind: 'authorize-directory',
                  directoryPath: authorizationRoot,
                  targetPath: initialTarget.absolutePath,
                },
        );
        if (!confirmed) return 'cancelled';
        authorizationRootToCommit = authorizationRoot;
      } else if (highRisk) {
        const confirmed = await this.confirmOnce(
          confirmationKey(params.sessionId, '', initialTarget.absolutePath),
          application
            ? {
                kind: 'open-application',
                targetPath: initialTarget.absolutePath,
                applicationName: application.name,
                ...(application.icon === undefined ? {} : { applicationIcon: application.icon }),
              }
            : { kind: 'open-executable', targetPath: initialTarget.absolutePath },
        );
        if (!confirmed) return 'cancelled';
      }
    } else if (highRisk) {
      const confirmed = await this.confirmOnce(
        confirmationKey(params.sessionId, '', initialTarget.absolutePath),
        application
          ? {
              kind: 'open-application',
              targetPath: initialTarget.absolutePath,
              applicationName: application.name,
              ...(application.icon === undefined ? {} : { applicationIcon: application.icon }),
            }
          : { kind: 'open-executable', targetPath: initialTarget.absolutePath },
      );
      if (!confirmed) return 'cancelled';
    }

    const current = await this.requireResolvedTarget(params);
    const currentTarget = await this.inspectResolvedTarget(current);
    const currentApplication = await this.dependencies.describeApplication(currentTarget);
    const currentHighRisk =
      Boolean(currentApplication) || isExecutableTarget(currentTarget, this.dependencies.platform);
    if (
      !sameResolvedTarget(initial, initialTarget, current, currentTarget) ||
      highRisk !== currentHighRisk ||
      Boolean(application) !== Boolean(currentApplication) ||
      application?.name !== currentApplication?.name
    ) {
      throw new Error('Terminal path changed while awaiting authorization.');
    }
    if (current.scope === 'external') {
      if (authorizationRootToCommit) {
        if (!isDescendantOrEqual(currentTarget.absolutePath, authorizationRootToCommit)) {
          throw new Error('Terminal path authorization is unavailable.');
        }
        this.authorize(params.sessionId, authorizationRootToCommit);
      } else if (!this.isAuthorized(params.sessionId, currentTarget.absolutePath)) {
        throw new Error('Terminal path authorization is unavailable.');
      }
    }

    const message = await this.dependencies.openPath(currentTarget.absolutePath);
    if (message) throw new Error(message);
    return 'opened';
  }

  /** Removes all native path grants owned by one Terminal session. */
  revokeSession(sessionId: TerminalSessionId): void {
    this.authorizedRoots.delete(sessionId);
  }

  /** Removes all grants after Runtime replacement or application shutdown. */
  clear(): void {
    this.authorizedRoots.clear();
  }

  /** Requires Runtime to resolve the Renderer request against an existing local Terminal session. */
  private async requireResolvedTarget(
    params: TerminalResolveLinkTargetParams,
  ): Promise<ResolvedTerminalLinkTarget> {
    const target = await this.dependencies.resolveTarget(params);
    if (target.status !== 'resolved') throw new Error('Terminal path is unavailable.');
    return target;
  }

  /** Re-resolves Workspace entries through FileManager before inspecting their native target. */
  private async inspectResolvedTarget(
    target: ResolvedTerminalLinkTarget,
  ): Promise<TerminalLinkTargetMetadata> {
    if (target.scope === 'workspace') {
      const nativeTarget = await this.dependencies.resolveWorkspaceTarget(
        target.workspaceId,
        target.relativePath ?? '',
      );
      if (nativeTarget.kind !== 'file' && nativeTarget.kind !== 'directory') {
        throw new Error('Terminal path is unavailable.');
      }
      return this.dependencies.inspectTarget(nativeTarget.absolutePath);
    }
    return this.dependencies.inspectTarget(target.absolutePath);
  }

  /** Checks only canonical descendants of roots granted to the same Terminal session. */
  private isAuthorized(sessionId: TerminalSessionId, targetPath: string): boolean {
    const roots = this.authorizedRoots.get(sessionId);
    return Boolean(roots && [...roots].some((root) => isDescendantOrEqual(targetPath, root)));
  }

  /** Records one canonical directory root for the lifetime of its Terminal session. */
  private authorize(sessionId: TerminalSessionId, root: string): void {
    const roots = this.authorizedRoots.get(sessionId) ?? new Set<string>();
    roots.add(resolve(root));
    this.authorizedRoots.set(sessionId, roots);
  }

  /** Coalesces matching prompts and serializes distinct native confirmation dialogs. */
  private confirmOnce(key: string, request: TerminalLinkConfirmation<TIcon>): Promise<boolean> {
    const pending = this.pendingConfirmations.get(key);
    if (pending) return pending;
    const confirmation = this.confirmationQueue.then(() => this.dependencies.confirm(request));
    this.confirmationQueue = confirmation.then(
      () => undefined,
      () => undefined,
    );
    this.pendingConfirmations.set(key, confirmation);
    void confirmation.then(
      () => this.pendingConfirmations.delete(key),
      () => this.pendingConfirmations.delete(key),
    );
    return confirmation;
  }
}

/** Uses exact path segments so similarly prefixed sibling directories never inherit a grant. */
export function isDescendantOrEqual(targetPath: string, rootPath: string): boolean {
  const relativePath = relative(resolve(rootPath), resolve(targetPath));
  return (
    relativePath === '' ||
    (relativePath !== '..' && !relativePath.startsWith(`..${sep}`) && !isAbsolute(relativePath))
  );
}

/** Classifies executable targets that require confirmation even inside an authorized directory. */
export function isExecutableTarget(
  target: TerminalLinkTargetMetadata,
  platform: NodeJS.Platform,
): boolean {
  if (target.kind === 'directory')
    return platform === 'darwin' && extname(target.absolutePath).toLowerCase() === '.app';
  if (platform === 'win32')
    return WINDOWS_EXECUTABLE_EXTENSIONS.has(extname(target.absolutePath).toLowerCase());
  return (target.mode & 0o111) !== 0;
}

function authorizationRootFor(target: TerminalLinkTargetMetadata): string {
  return target.kind === 'directory' ? target.absolutePath : dirname(target.absolutePath);
}

function confirmationKey(sessionId: TerminalSessionId, root: string, target?: string): string {
  return `${sessionId}\0${root}\0${target ?? ''}`;
}

function sameResolvedTarget(
  initial: ResolvedTerminalLinkTarget,
  initialTarget: TerminalLinkTargetMetadata,
  current: ResolvedTerminalLinkTarget,
  currentTarget: TerminalLinkTargetMetadata,
): boolean {
  return (
    initial.scope === current.scope &&
    initialTarget.absolutePath === currentTarget.absolutePath &&
    initialTarget.kind === currentTarget.kind &&
    initialTarget.device === currentTarget.device &&
    initialTarget.inode === currentTarget.inode &&
    initialTarget.mode === currentTarget.mode &&
    (initial.scope !== 'workspace' ||
      current.scope !== 'workspace' ||
      initial.workspaceId === current.workspaceId)
  );
}
