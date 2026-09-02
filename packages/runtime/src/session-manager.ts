import { randomUUID } from 'node:crypto';
import { ThreadIdSchema, type ProviderSession, type SendTurnInput, type StartSessionInput, type ThreadId, type TurnId, type TurnStartResult } from '@hearth/contracts';
import type { ProviderRegistry } from './provider-registry';
import type { RuntimeEventBus } from './event-bus';
import { HearthRuntimeError } from './errors';

interface ProviderSessionStorage {
  getSession(threadId: ThreadId): ProviderSession | undefined;
  saveSession(session: ProviderSession): void;
  saveTurn(threadId: ThreadId, turnId: TurnId, status: string, createdAt: string): void;
  listRecoverableSessions(): ProviderSession[];
  listSessions(): ProviderSession[];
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
      throw new HearthRuntimeError('SESSION_ALREADY_EXISTS', `Thread ${threadId} already has an active session.`);
    }
    const adapter = this.providers.get(input.providerInstanceId);
    const session = await adapter.startSession({ ...input, threadId });
    this.storage.saveSession(session);
    return session;
  }

  async sendTurn(input: SendTurnInput): Promise<TurnStartResult> {
    const session = this.requireStoredSession(input.threadId);
    if (session.activeTurnId) {
      throw new HearthRuntimeError('TURN_ALREADY_ACTIVE', `Thread ${input.threadId} already has an active turn.`);
    }
    if (session.status === 'recoveryFailed' || session.status === 'stopped') {
      throw new HearthRuntimeError('SESSION_NOT_READY', `Thread ${input.threadId} is ${session.status}.`);
    }
    const adapter = this.providers.get(session.providerInstanceId);
    const result = await adapter.sendTurn(input);
    this.storage.saveSession({ ...session, status: 'running', activeTurnId: result.turnId,
      resumeCursor: result.resumeCursor ?? session.resumeCursor, modelSelection: input.modelSelection ?? session.modelSelection,
      updatedAt: new Date().toISOString() });
    return result;
  }

  async interrupt(threadId: ThreadId, turnId?: TurnId): Promise<void> {
    const session = this.requireStoredSession(threadId);
    await this.providers.get(session.providerInstanceId).interruptTurn({ threadId, ...(turnId ? { turnId } : {}) });
    this.storage.saveSession({ ...session, status: 'interrupted', activeTurnId: undefined, updatedAt: new Date().toISOString() });
  }

  async stop(threadId: ThreadId): Promise<void> {
    const session = this.requireStoredSession(threadId);
    await this.providers.get(session.providerInstanceId).stopSession(threadId);
    this.storage.saveSession({ ...session, status: 'stopped', activeTurnId: undefined, updatedAt: new Date().toISOString() });
  }

  async recoverAll(): Promise<void> {
    for (const persisted of this.storage.listRecoverableSessions()) {
      const recoveryStartedAt = new Date().toISOString();
      if (persisted.status === 'running' && persisted.activeTurnId) {
        this.storage.saveTurn(persisted.threadId, persisted.activeTurnId, 'interrupted', recoveryStartedAt);
      }
      const interrupted = persisted.status === 'running'
        ? { ...persisted, status: 'interrupted' as const, activeTurnId: undefined, updatedAt: recoveryStartedAt }
        : persisted;
      this.storage.saveSession(interrupted);
      try {
        const recovered = await this.providers.get(interrupted.providerInstanceId).recoverSession({ session: interrupted });
        this.storage.saveSession({ ...recovered, createdAt: interrupted.createdAt, lastError: undefined });
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        this.storage.saveSession({ ...interrupted, status: 'recoveryFailed', activeTurnId: undefined, lastError: message, updatedAt: new Date().toISOString() });
        this.events.publish({ eventId: randomUUID(), type: 'thread.recovery.failed', createdAt: new Date().toISOString(),
          provider: interrupted.provider, providerInstanceId: interrupted.providerInstanceId,
          threadId: interrupted.threadId, payload: { message } });
      }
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
    if (!session) throw new HearthRuntimeError('SESSION_NOT_FOUND', `No persisted session for ${threadId}.`);
    return session;
  }
}
