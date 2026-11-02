import {
  ApplicationSessionSchema,
  WorkspaceSessionSchema,
  type GitRefChange,
  type ApplicationSession,
  type ProjectId,
  type ThreadId,
  type WorkspaceDirtyDraftRef,
  type WorkspaceId,
  type WorkspaceSession,
} from '@hearth/contracts';
import {
  remapGitRemotePreferences,
  createApplicationSession,
  createWorkspaceSession,
  normalizeWorkspaceSession,
} from '@hearth/core';
import type { RuntimeStorage } from './storage';
import { HearthRuntimeError } from './errors.ts';

const WRITE_DEBOUNCE_MS = 1_000;
const MAX_WRITE_DELAY_MS = 5_000;

/**
 * Owns recoverable session state and coalesces UI churn behind one persistence interface.
 * Callers observe updated memory immediately and never coordinate SQLite timers themselves.
 */
export class SessionSnapshotStore {
  private readonly workspaceSessions = new Map<WorkspaceId, WorkspaceSession>();
  private chatThreadsByWorkspace?: Map<WorkspaceId, Set<ThreadId>>;
  private applicationSession?: ApplicationSession;
  private readonly dirtyWorkspaceIds = new Set<WorkspaceId>();
  private applicationDirty = false;
  private trailingTimer?: ReturnType<typeof setTimeout>;
  private maximumTimer?: ReturnType<typeof setTimeout>;
  private readonly listeners = new Set<(session: WorkspaceSession) => void>();

  /** Observes accepted Workspace state and already-committed archive transactions. */
  onWorkspaceChanged(listener: (session: WorkspaceSession) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  constructor(private readonly storage: RuntimeStorage) {}

  getWorkspace(workspaceId: WorkspaceId): WorkspaceSession {
    const cached = this.workspaceSessions.get(workspaceId);
    if (cached) return cached;
    const persisted = this.storage.getWorkspaceSession(workspaceId);
    const session = persisted
      ? normalizeWorkspaceSession(persisted)
      : createWorkspaceSession(workspaceId);
    this.workspaceSessions.set(workspaceId, session);
    this.indexChatThreads(session);
    // Persist only when structural migration or reference repair changed the durable snapshot.
    if (persisted && JSON.stringify(session) !== JSON.stringify(persisted)) {
      this.dirtyWorkspaceIds.add(workspaceId);
      this.scheduleFlush();
    }
    return session;
  }

  /** Rewrites repository-scoped selectors without replacing unrelated session state. */
  remapGitRemote(workspaceIds: readonly WorkspaceId[], changes: readonly GitRefChange[]): void {
    for (const workspaceId of workspaceIds) {
      const session = this.getWorkspace(workspaceId);
      const preferences = session.sidebar.sourceControl;
      const next = remapGitRemotePreferences(preferences, changes);
      if (JSON.stringify(next) === JSON.stringify(preferences)) continue;
      this.updateWorkspace({
        ...session,
        sidebar: { ...session.sidebar, sourceControl: next },
        updatedAt: new Date().toISOString(),
      });
    }
  }

  /** Lists current Workspace snapshots while preserving unsaved in-memory Tab changes. */
  listWorkspaces(): WorkspaceSession[] {
    const sessions = new Map<WorkspaceId, WorkspaceSession>();
    for (const persisted of this.storage.listWorkspaceSessions()) {
      const session = normalizeWorkspaceSession(persisted);
      sessions.set(session.workspaceId, session);
    }
    for (const [workspaceId, session] of this.workspaceSessions) sessions.set(workspaceId, session);
    return [...sessions.values()];
  }

  /** Seeds Chat references once, then reads the index maintained by accepted Workspace changes. */
  listOpenChatThreadIds(): Set<ThreadId> {
    if (!this.chatThreadsByWorkspace) {
      const workspaces = this.listWorkspaces();
      this.chatThreadsByWorkspace = new Map();
      for (const session of workspaces) this.indexChatThreads(session);
    }
    const ids = new Set<ThreadId>();
    for (const threads of this.chatThreadsByWorkspace.values())
      for (const threadId of threads) ids.add(threadId);
    return ids;
  }

  private indexChatThreads(session: WorkspaceSession): void {
    if (!this.chatThreadsByWorkspace) return;
    const ids = new Set<ThreadId>();
    for (const tab of session.tabs)
      if (tab.kind === 'chat' && tab.status === 'ready') ids.add(tab.threadId);
    if (ids.size) this.chatThreadsByWorkspace.set(session.workspaceId, ids);
    else this.chatThreadsByWorkspace.delete(session.workspaceId);
  }

  updateWorkspace(input: WorkspaceSession): WorkspaceSession {
    const session = normalizeWorkspaceSession(input);
    const previous = this.getWorkspace(session.workspaceId);
    for (const tab of previous.tabs) {
      if (tab.kind !== 'chat' || tab.status !== 'ready' || !('threadId' in tab)) continue;
      const next = session.tabs.find((candidate) => candidate.id === tab.id);
      if (
        next &&
        (next.kind !== 'chat' ||
          next.status !== 'ready' ||
          !('threadId' in next) ||
          next.threadId !== tab.threadId ||
          next.workspaceId !== tab.workspaceId)
      ) {
        throw new HearthRuntimeError(
          'CHAT_TAB_BINDING_IMMUTABLE',
          'A Chat tab cannot be rebound to another Thread.',
        );
      }
    }
    this.workspaceSessions.set(session.workspaceId, session);
    this.indexChatThreads(session);
    this.dirtyWorkspaceIds.add(session.workspaceId);
    this.scheduleFlush();
    for (const listener of this.listeners) listener(session);
    return session;
  }

  /** Adopts a Workspace snapshot already committed by another Runtime-owned transaction. */
  adoptPersistedWorkspace(input: WorkspaceSession): WorkspaceSession {
    const session = normalizeWorkspaceSession(input);
    this.workspaceSessions.set(session.workspaceId, session);
    this.indexChatThreads(session);
    this.dirtyWorkspaceIds.delete(session.workspaceId);
    for (const listener of this.listeners) listener(session);
    return session;
  }

  /** Drops removed Workspace snapshots so a later debounced flush cannot recreate stale state. */
  forgetWorkspaces(workspaceIds: readonly WorkspaceId[], removedProjectId?: ProjectId): void {
    for (const workspaceId of workspaceIds) {
      this.workspaceSessions.delete(workspaceId);
      this.chatThreadsByWorkspace?.delete(workspaceId);
      this.dirtyWorkspaceIds.delete(workspaceId);
    }
    const application = this.getApplication();
    if (
      (application.currentWorkspaceId && workspaceIds.includes(application.currentWorkspaceId)) ||
      (removedProjectId && application.currentProjectId === removedProjectId)
    ) {
      this.updateApplication({
        ...application,
        currentProjectId: null,
        currentWorkspaceId: null,
        currentView: 'standalone-chat',
        updatedAt: new Date().toISOString(),
      });
      this.flush();
    }
  }

  /** Lists persisted dirty editor owners without transferring their potentially large draft content. */
  listDirtyDrafts(): WorkspaceDirtyDraftRef[] {
    const sessions = new Map<WorkspaceId, WorkspaceSession>();
    for (const persisted of this.storage.listWorkspaceSessions()) {
      const session = normalizeWorkspaceSession(persisted);
      sessions.set(session.workspaceId, session);
    }
    for (const [workspaceId, session] of this.workspaceSessions) sessions.set(workspaceId, session);

    const result: WorkspaceDirtyDraftRef[] = [];
    for (const session of sessions.values()) {
      for (const tab of session.tabs) {
        if (
          tab.kind === 'file' &&
          tab.status === 'ready' &&
          !tab.externalPath &&
          tab.dirtyDraftContent !== undefined
        ) {
          result.push({
            workspaceId: session.workspaceId,
            tabId: tab.id,
            owner: 'file',
            relativePath: tab.relativePath,
            diskBaseline: tab.diskBaseline,
          });
        }
      }
    }
    return result;
  }

  getApplication(): ApplicationSession {
    if (!this.applicationSession)
      this.applicationSession = this.storage.getApplicationSession() ?? createApplicationSession();
    return this.applicationSession;
  }

  updateApplication(input: ApplicationSession): ApplicationSession {
    const session = ApplicationSessionSchema.parse(input);
    this.applicationSession = session;
    this.applicationDirty = true;
    this.scheduleFlush();
    return session;
  }

  /** Persists all current dirty snapshots in bounded transactions. */
  flush(): void {
    this.clearTimers();
    const workspaceSessions = [...this.dirtyWorkspaceIds]
      .map((workspaceId) => this.workspaceSessions.get(workspaceId))
      .filter((session): session is WorkspaceSession => Boolean(session));
    if (workspaceSessions.length > 0) this.storage.saveWorkspaceSessions(workspaceSessions);
    if (this.applicationDirty && this.applicationSession)
      this.storage.saveApplicationSession(this.applicationSession);
    this.dirtyWorkspaceIds.clear();
    this.applicationDirty = false;
  }

  close(): void {
    this.flush();
    this.listeners.clear();
    this.chatThreadsByWorkspace = undefined;
  }

  private scheduleFlush(): void {
    if (this.trailingTimer) clearTimeout(this.trailingTimer);
    this.trailingTimer = setTimeout(() => this.flush(), WRITE_DEBOUNCE_MS);
    this.trailingTimer.unref?.();
    if (!this.maximumTimer) {
      this.maximumTimer = setTimeout(() => this.flush(), MAX_WRITE_DELAY_MS);
      this.maximumTimer.unref?.();
    }
  }

  private clearTimers(): void {
    if (this.trailingTimer) clearTimeout(this.trailingTimer);
    if (this.maximumTimer) clearTimeout(this.maximumTimer);
    this.trailingTimer = undefined;
    this.maximumTimer = undefined;
  }
}
