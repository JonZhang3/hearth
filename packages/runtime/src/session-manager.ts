import { randomUUID } from 'node:crypto';
import {
  ThreadIdSchema,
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

export class SessionManager {
  constructor(
    private readonly providers: ProviderRegistry,
    private readonly storage: ProviderSessionStorage,
    private readonly events: RuntimeEventBus,
  ) {}

  async start(input: StartSessionInput): Promise<ProviderSession> {
    const threadId = input.threadId ?? ThreadIdSchema.parse(randomUUID());
    const existing = this.storage.getSession(threadId);
    if (existing && existing.status !== 'stopped') {
      throw new HearthRuntimeError(
        'SESSION_ALREADY_EXISTS',
        `Thread ${threadId} already has an active session.`,
      );
    }
    const adapter = this.providers.get(input.providerInstanceId);
    const session = await adapter.startSession({ ...input, threadId });
    this.storage.saveSession(session);
    return session;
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
    const adapter = this.providers.get(session.providerInstanceId);
    const result = await adapter.sendTurn(input);
    const latest = this.storage.getSession(input.threadId) ?? session;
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
    await this.providers
      .get(session.providerInstanceId)
      .interruptTurn({ threadId, ...(turnId ? { turnId } : {}) });
    this.storage.saveSession({
      ...session,
      status: 'interrupted',
      activeTurnId: undefined,
      updatedAt: new Date().toISOString(),
    });
  }

  async stop(threadId: ThreadId): Promise<void> {
    const session = this.requireStoredSession(threadId);
    await this.providers.get(session.providerInstanceId).stopSession(threadId);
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
  async ensureReady(input: StartSessionInput & { threadId: ThreadId }): Promise<ProviderSession> {
    const existing = this.storage.getSession(input.threadId);
    if (!existing) return this.start(input);
    const existingAdapter = this.providers.get(existing.providerInstanceId);
    if (existing.providerInstanceId !== input.providerInstanceId) {
      if (existingAdapter.hasSession(input.threadId)) await this.stop(input.threadId);
      return this.start(input);
    }
    if (existingAdapter.hasSession(input.threadId)) return existing;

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

  /** Stops inactive sessions while preserving running turns and pending interactions. */
  async cleanupIdle(maxIdleMs: number, currentTime = Date.now()): Promise<number> {
    let stopped = 0;
    for (const session of this.storage.listSessions()) {
      if (session.status !== 'ready' && session.status !== 'interrupted') continue;
      if (currentTime - Date.parse(session.updatedAt) < maxIdleMs) continue;
      await this.stop(session.threadId);
      stopped += 1;
    }
    return stopped;
  }

  private requireStoredSession(threadId: ThreadId): ProviderSession {
    const session = this.storage.getSession(threadId);
    if (!session)
      throw new HearthRuntimeError('SESSION_NOT_FOUND', `No persisted session for ${threadId}.`);
    return session;
  }

  /** Persists a recovered Session without replacing its original creation time. */
  private async recoverStoredSession(session: ProviderSession): Promise<ProviderSession> {
    const recovered = await this.providers
      .get(session.providerInstanceId)
      .recoverSession({ session });
    const next = { ...recovered, createdAt: session.createdAt, lastError: undefined };
    this.storage.saveSession(next);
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
