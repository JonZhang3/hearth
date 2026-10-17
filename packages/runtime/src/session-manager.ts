import { randomUUID } from 'node:crypto';
import {
  ThreadIdSchema,
  type ProviderAccountId,
  type ProviderSession,
  type SendTurnInput,
  type StartSessionInput,
  type ThreadId,
  type TurnId,
  type TurnStartResult,
} from '@hearth/contracts';
import type { ProviderRegistry } from './provider-registry';
import type { RuntimeEventBus } from './event-bus';
import { HearthRuntimeError } from './errors';
import { isChatWriterConflict } from '@hearth/core';

interface ProviderSessionStorage {
  getChatThread?(threadId: ThreadId): unknown;
  getSession(threadId: ThreadId): ProviderSession | undefined;
  saveSession(session: ProviderSession): void;
  saveTurn(threadId: ThreadId, turnId: TurnId, status: string, createdAt: string): void;
  getTurnStatus(threadId: ThreadId, turnId: TurnId): string | undefined;
  listRecoverableSessions(): ProviderSession[];
  listSessions(): ProviderSession[];
}

export interface SessionRecoveryResult {
  threadId: ThreadId;
  status: 'recovered' | 'failed';
  interruptedTurnId?: TurnId;
}

export interface SessionRecoveryContext {
  session: ProviderSession;
  interruptedTurnId?: TurnId;
  recoveryStartedAt: string;
}

/** Starts a session with an explicit account; undefined follows the Provider's active account. */
export type SessionStartInput = StartSessionInput & {
  /** Explicit local name for Providers that persist a session only after its first prompt. */
  title?: string;
  providerAccountId?: ProviderAccountId | null;
};

export class SessionManager {
  private readonly removedSessions = new Map<ThreadId, ProviderSession>();
  private readonly residentIds = new Set<ThreadId>();
  private readonly startingIds = new Set<ThreadId>();
  private readonly pendingCleanup = new Map<ThreadId, number>();
  constructor(
    private readonly providers: ProviderRegistry,
    private readonly storage: ProviderSessionStorage,
    private readonly events: RuntimeEventBus,
  ) {}

  /** Keeps cleanup ownership after local deletion, including shutdown failures. */
  releaseRemoved(session: ProviderSession): Promise<void> {
    this.removedSessions.set(session.threadId, session);
    this.residentIds.add(session.threadId);
    return this.stop(session.threadId);
  }

  isRemoved(threadId: ThreadId): boolean {
    return this.removedSessions.has(threadId);
  }

  /** Adopts a fork only after its Thread and cursor are durably committed. */
  adoptFork(session: ProviderSession): void {
    this.residentIds.add(session.threadId);
  }

  async start(request: SessionStartInput): Promise<ProviderSession> {
    const { providerAccountId: requestedAccountId, ...input } = request;
    const threadId = input.threadId ?? ThreadIdSchema.parse(randomUUID());
    const existing = this.storage.getSession(threadId);
    if (existing && existing.status !== 'stopped') {
      throw new HearthRuntimeError(
        'SESSION_ALREADY_EXISTS',
        `Thread ${threadId} already has an active session.`,
      );
    }
    const providerAccountId =
      requestedAccountId !== undefined
        ? requestedAccountId
        : typeof this.providers.activeAccountId === 'function'
          ? this.providers.activeAccountId(input.providerInstanceId)
          : null;
    const adapter = this.providers.get(input.providerInstanceId, providerAccountId);
    const hadLocalThread = Boolean(this.storage.getChatThread?.(threadId));
    this.startingIds.add(threadId);
    try {
      const started = await adapter.startSession({ ...input, threadId });
      const session = { ...started, providerAccountId };
      this.residentIds.add(threadId);
      // A local removal may finish while the Provider is starting the session.
      if (!hadLocalThread || this.storage.getChatThread?.(threadId))
        this.storage.saveSession(session);
      return session;
    } finally {
      this.startingIds.delete(threadId);
    }
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const session = this.requireStoredSession(input.threadId);
    if (session.activeTurnId) {
      throw new HearthRuntimeError(
        'TURN_ALREADY_ACTIVE',
        `Thread ${input.threadId} already has an active turn.`,
      );
    }
    if (session.status === 'recoveryFailed' || session.status === 'stopped') {
      throw new HearthRuntimeError(
        'SESSION_NOT_READY',
        `Thread ${input.threadId} is ${session.status}.`,
      );
    }
    const adapter = this.providers.get(
      session.providerInstanceId,
      session.providerAccountId ?? null,
    );
    const result = await adapter.sendTurn(input);
    const latest = this.storage.getSession(input.threadId);
    if (!latest) return result;
    const turnStatus = this.storage.getTurnStatus(input.threadId, result.turnId);
    const turnSettled =
      turnStatus === 'completed' || turnStatus === 'interrupted' || turnStatus === 'failed';
    this.storage.saveSession({
      ...latest,
      ...(turnSettled ? {} : { status: 'running' as const, activeTurnId: result.turnId }),
      resumeCursor: result.resumeCursor ?? latest.resumeCursor,
      modelSelection: input.modelSelection ?? latest.modelSelection,
      runtimeMode: input.runtimeMode ?? latest.runtimeMode,
      autoAcceptPermissions: input.autoAcceptPermissions ?? latest.autoAcceptPermissions,
      updatedAt: new Date().toISOString(),
    });
    return result;
  }

  async interrupt(threadId: ThreadId, turnId?: TurnId): Promise<void> {
    const session = this.requireStoredSession(threadId);
    const adapter = this.sessionAdapter(session);
    if (adapter) await adapter.interruptTurn({ threadId, ...(turnId ? { turnId } : {}) });
    else if (session.activeTurnId)
      this.storage.saveTurn(
        threadId,
        session.activeTurnId,
        'interrupted',
        new Date().toISOString(),
      );
    this.storage.saveSession({
      ...session,
      status: 'interrupted',
      activeTurnId: undefined,
      updatedAt: new Date().toISOString(),
    });
  }

  /** Cleanup ownership survives projection changes caused by a failed recovery. */
  cleanupRetryAt(threadId: ThreadId): number | undefined {
    return this.pendingCleanup.get(threadId);
  }

  async stop(threadId: ThreadId, currentTime = Date.now()): Promise<void> {
    const session = this.requireStoredSession(threadId);
    const adapter = this.sessionAdapter(session);
    if (!adapter) {
      this.pendingCleanup.delete(threadId);
      this.residentIds.delete(threadId);
      this.stopPersistedSession(session);
      return;
    }
    try {
      await adapter.stopSession(threadId);
    } catch (error) {
      if (adapter.hasSession(threadId)) {
        this.residentIds.add(threadId);
        this.pendingCleanup.set(threadId, currentTime + 60_000);
      }
      throw error;
    }
    this.pendingCleanup.delete(threadId);
    this.residentIds.delete(threadId);
    if (this.removedSessions.delete(threadId)) return;
    this.storage.saveSession({
      ...session,
      status: 'stopped',
      activeTurnId: undefined,
      updatedAt: new Date().toISOString(),
    });
  }

  /** Recovers every persisted native Session and reports Turns interrupted by the prior process exit. */
  async recoverAll(
    beforeRecover?: (context: SessionRecoveryContext) => Promise<void>,
  ): Promise<SessionRecoveryResult[]> {
    const results: SessionRecoveryResult[] = [];
    for (const persisted of this.storage.listRecoverableSessions()) {
      const recoveryStartedAt = new Date().toISOString();
      const interruptedTurnId = persisted.status === 'running' ? persisted.activeTurnId : undefined;
      if (interruptedTurnId)
        this.storage.saveTurn(
          persisted.threadId,
          interruptedTurnId,
          'interrupted',
          recoveryStartedAt,
        );
      const interrupted =
        persisted.status === 'running'
          ? {
              ...persisted,
              status: 'interrupted' as const,
              activeTurnId: undefined,
              updatedAt: recoveryStartedAt,
            }
          : persisted;
      this.storage.saveSession(interrupted);
      try {
        await beforeRecover?.({
          session: interrupted,
          ...(interruptedTurnId ? { interruptedTurnId } : {}),
          recoveryStartedAt,
        });
        await this.recoverStoredSession(interrupted);
        results.push({
          threadId: interrupted.threadId,
          status: 'recovered',
          ...(interruptedTurnId ? { interruptedTurnId } : {}),
        });
      } catch (error) {
        this.recordRecoveryFailure(interrupted, error);
        results.push({
          threadId: interrupted.threadId,
          status: 'failed',
          ...(interruptedTurnId ? { interruptedTurnId } : {}),
        });
      }
    }
    return results;
  }

  /** Restores or recreates the native Session needed by a new Chat turn. */
  async ensureReady(input: SessionStartInput & { threadId: ThreadId }): Promise<ProviderSession> {
    let existing = this.storage.getSession(input.threadId);
    if (!existing) return this.start(input);
    const accountChanged =
      input.providerAccountId !== undefined &&
      input.providerAccountId !== (existing.providerAccountId ?? null);
    const existingAdapter = this.sessionAdapter(existing);
    if (existing.providerInstanceId !== input.providerInstanceId || accountChanged) {
      if (existingAdapter?.hasSession(input.threadId)) await this.stop(input.threadId);
      else this.stopPersistedSession(existing);
      return this.start(input);
    }
    if (!existingAdapter)
      throw new HearthRuntimeError(
        'PROVIDER_ACCOUNT_REMOVED',
        'This conversation uses a Provider account that has been removed. Change Provider or start a new conversation.',
      );
    if (
      existingAdapter.hasSession(input.threadId) &&
      existingAdapter.isSessionReady?.(input.threadId) === false
    ) {
      // Cleanup failure is not a native recovery failure. Keep its independent retry state.
      await this.stop(input.threadId);
      existing = this.storage.getSession(input.threadId) ?? existing;
    }
    if (
      existingAdapter.hasSession(input.threadId) &&
      (existingAdapter.isSessionReady?.(input.threadId) ?? true)
    ) {
      this.residentIds.add(input.threadId);
      return existing;
    }

    const candidate: ProviderSession = {
      ...existing,
      providerInstanceId: input.providerInstanceId,
      cwd: input.cwd,
      runtimeMode: input.runtimeMode,
      autoAcceptPermissions: input.autoAcceptPermissions,
      modelSelection: input.modelSelection,
      status: 'interrupted',
      activeTurnId: undefined,
      updatedAt: new Date().toISOString(),
    };
    if (candidate.resumeCursor) {
      try {
        return await this.recoverStoredSession(candidate);
      } catch (error) {
        if (!isChatWriterConflict(error)) this.recordRecoveryFailure(candidate, error);
        throw error;
      }
    }

    this.storage.saveSession({ ...candidate, status: 'stopped' });
    return this.start(input);
  }

  /** Invalidates persisted live state after process startup without eagerly resuming Providers. */
  async prepareForStartup(
    beforePrepare?: (context: SessionRecoveryContext) => Promise<void>,
  ): Promise<void> {
    for (const persisted of this.storage.listRecoverableSessions()) {
      const recoveryStartedAt = new Date().toISOString();
      const interruptedTurnId = persisted.status === 'running' ? persisted.activeTurnId : undefined;
      if (interruptedTurnId)
        this.storage.saveTurn(
          persisted.threadId,
          interruptedTurnId,
          'interrupted',
          recoveryStartedAt,
        );
      const prepared = {
        ...persisted,
        status: 'interrupted' as const,
        activeTurnId: undefined,
        updatedAt: recoveryStartedAt,
      };
      this.storage.saveSession(prepared);
      await beforePrepare?.({
        session: prepared,
        ...(interruptedTurnId ? { interruptedTurnId } : {}),
        recoveryStartedAt,
      });
    }
  }

  /** Historical database rows alone never prove that an execution is live. */
  hasResidentSession(threadId: ThreadId): boolean {
    if (this.startingIds.has(threadId)) return true;
    if (!this.residentIds.has(threadId)) return false;
    const session = this.storage.getSession(threadId);
    return !!session && this.sessionAdapter(session)?.hasSession(threadId) === true;
  }

  /** Lists only sessions made resident by this Runtime, without scanning historical records. */
  residentSessions(): ProviderSession[] {
    const sessions: ProviderSession[] = [];
    for (const id of this.residentIds) {
      const session = this.storage.getSession(id) ?? this.removedSessions.get(id);
      if (!session || !this.sessionAdapter(session)?.hasSession(id)) {
        this.residentIds.delete(id);
        this.pendingCleanup.delete(id);
        this.removedSessions.delete(id);
      } else sessions.push(session);
    }
    return sessions;
  }

  /** ChatManager adds command, interaction, and child-work guards before calling stop. */
  async cleanupIdle(maxIdleMs: number, currentTime = Date.now()): Promise<number> {
    let stopped = 0;
    for (const session of this.residentSessions()) {
      if (!session.resumeCursor || session.activeTurnId) continue;
      const retryAt = this.cleanupRetryAt(session.threadId);
      if (retryAt !== undefined) {
        if (currentTime < retryAt) continue;
      } else {
        if (session.status !== 'ready' && session.status !== 'interrupted') continue;
        if (currentTime - Date.parse(session.updatedAt) < maxIdleMs) continue;
      }
      await this.stop(session.threadId, currentTime);
      stopped += 1;
    }
    return stopped;
  }

  private requireStoredSession(threadId: ThreadId): ProviderSession {
    const session = this.storage.getSession(threadId) ?? this.removedSessions.get(threadId);
    if (!session)
      throw new HearthRuntimeError('SESSION_NOT_FOUND', `No persisted session for ${threadId}.`);
    return session;
  }

  /** Resolves the live adapter for cleanup, tolerating Providers and accounts that were removed. */
  private sessionAdapter(session: ProviderSession) {
    if (typeof this.providers.findAdapter === 'function')
      return this.providers.findAdapter(session.providerInstanceId, session.providerAccountId);
    return this.providers.get(session.providerInstanceId, session.providerAccountId ?? null);
  }

  private stopPersistedSession(session: ProviderSession): void {
    if (this.removedSessions.delete(session.threadId)) return;
    const updatedAt = new Date().toISOString();
    if (session.activeTurnId)
      this.storage.saveTurn(session.threadId, session.activeTurnId, 'interrupted', updatedAt);
    this.storage.saveSession({
      ...session,
      status: 'stopped',
      activeTurnId: undefined,
      updatedAt,
    });
  }

  /** Persists a recovered Session without replacing its original creation time. */
  private async recoverStoredSession(session: ProviderSession): Promise<ProviderSession> {
    const recovered = await this.providers
      .get(session.providerInstanceId, session.providerAccountId ?? null)
      .recoverSession({ session });
    const next = {
      ...recovered,
      providerAccountId: session.providerAccountId ?? null,
      createdAt: session.createdAt,
      lastError: undefined,
    };
    this.storage.saveSession(next);
    this.residentIds.add(next.threadId);
    return next;
  }

  /** Persists and publishes a recoverable failure for both startup and on-demand recovery. */
  private recordRecoveryFailure(session: ProviderSession, error: unknown): void {
    const message = error instanceof Error ? error.message : String(error);
    const createdAt = new Date().toISOString();
    this.storage.saveSession({
      ...session,
      status: 'recoveryFailed',
      activeTurnId: undefined,
      lastError: message,
      updatedAt: createdAt,
    });
    this.events.publish({
      eventId: randomUUID(),
      type: 'thread.recovery.failed',
      createdAt,
      provider: session.provider,
      providerInstanceId: session.providerInstanceId,
      threadId: session.threadId,
      payload: { message },
    });
  }
}
