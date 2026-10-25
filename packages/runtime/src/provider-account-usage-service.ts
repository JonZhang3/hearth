import {
  CodexResetCreditConsumeResultSchema,
  ProviderAccountUsageSnapshotSchema,
  type CodexResetCreditConsumeInput,
  type CodexResetCreditConsumeResult,
  type CodexResetCreditOutcome,
  type CodexResetCredits,
  type ProviderAccountId,
  type ProviderAccountUsageRefreshInput,
  type ProviderAccountUsageSnapshot,
  type ProviderBackgroundActivity,
  type ProviderInstanceId,
  type ProviderUsageWindow,
} from '@hearth/contracts';
import { createHash, randomUUID } from 'node:crypto';
import {
  CodexResetRequestError,
  consumeCodexResetCredit,
  fetchCodexResetCreditDetails,
  type CodexResetCreditDetails,
} from './codex-reset-credit-client.ts';
import type { RuntimeEventBus } from './event-bus.ts';
import type { ProviderAccountService } from './provider-account-service.ts';
import type { ProviderRegistry } from './provider-registry.ts';
import type { RuntimeStorage, StoredCodexResetAttempt } from './storage.ts';

const REFRESH_INTERVAL_MS = 15 * 60_000;
const RESUME_REFRESH_AGE_MS = 5 * 60_000;
const LIVE_CLAUDE_DEDUPE_MS = 30_000;
const CLAUDE_TURN_REFRESH_AGE_MS = 30_000;
const REQUEST_TIMEOUT_MS = 10_000;
// Keeps the initial list RPC well inside Main's IPC timeout; later results arrive as events.
const LIST_WAIT_MS = 5_000;
const CLAUDE_USAGE_URL = 'https://api.anthropic.com/api/oauth/usage';

type Fetch = typeof globalThis.fetch;
type UsageTarget = {
  providerInstanceId: ProviderInstanceId;
  accountId: ProviderAccountId | null;
  provider: 'codex' | 'claude';
};
type UsageFetchTask = {
  promise: Promise<ProviderAccountUsageSnapshot>;
  skipRecentClaudeUsage: boolean;
  skipped: boolean;
};
type ResetAttemptStorage = Pick<
  RuntimeStorage,
  'getCodexResetAttempt' | 'saveCodexResetAttempt' | 'deleteCodexResetAttempt'
>;

export interface AccountUsageUpdate {
  providerInstanceId: ProviderInstanceId;
  accountId: ProviderAccountId | null;
  payload: Record<string, unknown>;
}

function record(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

function number(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

function text(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value.trim() : undefined;
}

function clampPercent(value: number): number {
  return Math.min(100, Math.max(0, value));
}

function resetIso(value: unknown, seconds = false): string | null {
  const numeric = number(value);
  const timestamp =
    numeric === undefined
      ? Date.parse(String(value ?? ''))
      : numeric * (seconds ? 1000 : numeric < 10_000_000_000 ? 1000 : 1);
  return Number.isFinite(timestamp) ? new Date(timestamp).toISOString() : null;
}

function codexWindow(value: unknown, fallbackMinutes: number): ProviderUsageWindow | null {
  const source = record(value);
  const usedPercent = number(source?.usedPercent);
  if (usedPercent === undefined) return null;
  return {
    usedPercent: clampPercent(usedPercent),
    windowMinutes: fallbackMinutes,
    resetsAt: resetIso(source?.resetsAt, true),
  };
}

function codexCreditTimestamp(value: unknown): string | null {
  return resetIso(value);
}

function codexWindows(value: unknown) {
  const limits = record(value);
  const windows = [record(limits?.primary), record(limits?.secondary)];
  const findWindow = (minutes: number) =>
    windows.find((window) => {
      const duration = number(window?.windowDurationMins);
      return duration !== undefined && Math.abs(duration - minutes) <= 1;
    });
  return {
    session: codexWindow(findWindow(300), 300),
    weekly: codexWindow(findWindow(10_080), 10_080),
  };
}

function codexResetCreditDetails(value: unknown): CodexResetCreditDetails | null {
  const source = record(value);
  const availableCount = number(source?.availableCount);
  if (availableCount === undefined) return null;
  const availableCredits = Array.isArray(source?.credits)
    ? source.credits.flatMap((candidate) => {
        const credit = record(candidate);
        if (String(credit?.status ?? '').toLowerCase() !== 'available') return [];
        return [
          {
            grantedAt: codexCreditTimestamp(credit?.grantedAt),
            expiresAt: codexCreditTimestamp(credit?.expiresAt),
          },
        ];
      })
    : [];
  availableCredits.sort((left, right) =>
    (left.expiresAt ?? '9999').localeCompare(right.expiresAt ?? '9999'),
  );
  return {
    availableCount: Math.max(0, Math.floor(availableCount)),
    nextExpiresAt:
      codexCreditTimestamp(source?.nextExpiresAt) ??
      availableCredits.find(({ expiresAt }) => expiresAt !== null)?.expiresAt ??
      null,
    availableCredits,
  };
}

function withOfferRevision(
  details: CodexResetCreditDetails,
  session: ProviderUsageWindow | null,
  weekly: ProviderUsageWindow | null,
): CodexResetCredits {
  const offerRevision = createHash('sha256')
    .update(
      JSON.stringify({
        availableCount: details.availableCount,
        nextExpiresAt: details.nextExpiresAt,
        availableCredits: details.availableCredits,
        session,
        weekly,
      }),
    )
    .digest('hex');
  return { ...details, offerRevision };
}

function claudeWindow(value: unknown, windowMinutes: number): ProviderUsageWindow | null {
  const source = record(value);
  const usedPercent = number(source?.utilization) ?? number(source?.used_percentage);
  if (usedPercent === undefined) return null;
  return {
    usedPercent: clampPercent(usedPercent),
    windowMinutes,
    resetsAt: resetIso(source?.resets_at),
  };
}

function sameWindow(left: ProviderUsageWindow | null, right: ProviderUsageWindow | null): boolean {
  return (
    left === right ||
    (left !== null &&
      right !== null &&
      left.usedPercent === right.usedPercent &&
      left.windowMinutes === right.windowMinutes &&
      left.resetsAt === right.resetsAt)
  );
}

function findString(value: unknown, keys: ReadonlySet<string>, depth = 0): string | null {
  if (depth > 4) return null;
  const source = record(value);
  if (!source) return null;
  for (const [key, child] of Object.entries(source)) {
    if (keys.has(key) && text(child)) return text(child)!;
    const nested = findString(child, keys, depth + 1);
    if (nested) return nested;
  }
  return null;
}

function parseClaudeOauth(raw: string): Record<string, unknown> | null {
  try {
    return record(record(JSON.parse(raw))?.claudeAiOauth) ?? null;
  } catch {
    return null;
  }
}

/** Rejects once the signal aborts so callers that cannot take a signal stop blocking shutdown. */
function untilAborted<T>(promise: Promise<T>, signal: AbortSignal): Promise<T> {
  if (signal.aborted) return Promise.reject(signal.reason);
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(signal.reason);
    signal.addEventListener('abort', onAbort, { once: true });
    promise.then(resolve, reject).finally(() => signal.removeEventListener('abort', onAbort));
  });
}

/** Owns account-scoped quota reads, caching, and Renderer-safe projections. */
export class ProviderAccountUsageService {
  private readonly snapshots = new Map<string, ProviderAccountUsageSnapshot>();
  private readonly tasks = new Map<string, UsageFetchTask>();
  private readonly lifetime = new AbortController();
  private readonly lastLiveClaudeUpdate = new Map<string, number>();
  private readonly lastClaudeStatusLineReceivedAt = new Map<string, number>();
  private readonly resetTasks = new Map<string, Promise<CodexResetCreditConsumeResult>>();
  private readonly volatileResetAttempts = new Map<string, StoredCodexResetAttempt>();
  private queueTail: Promise<void> = Promise.resolve();
  private timer?: NodeJS.Timeout;
  private active = true;
  private closed = false;

  constructor(
    private readonly providers: ProviderRegistry,
    private readonly accounts: ProviderAccountService,
    private readonly events: RuntimeEventBus,
    private readonly request: Fetch = globalThis.fetch,
    private readonly now: () => number = Date.now,
    private readonly resetAttemptStorage?: ResetAttemptStorage,
  ) {}

  start(): Promise<void> {
    if (this.timer) return Promise.resolve();
    const refresh = this.refresh({})
      .then(() => undefined)
      .catch(() => undefined);
    this.timer = setInterval(() => {
      if (this.active) void this.refresh({}).catch(() => undefined);
    }, REFRESH_INTERVAL_MS);
    this.timer.unref();
    return refresh;
  }

  reportActivity(activity: ProviderBackgroundActivity): void {
    const wasActive = this.active;
    this.active = activity.visible && (activity.focused || activity.recentlyInteracted);
    if (!wasActive && this.active)
      void this.refreshStale(RESUME_REFRESH_AGE_MS).catch(() => undefined);
  }

  async list(refresh = true): Promise<ProviderAccountUsageSnapshot[]> {
    if (!refresh) return this.values();
    const targets = await this.targets({});
    const refreshed = this.refreshTargetsIfStale(targets, REFRESH_INTERVAL_MS);
    let timer: NodeJS.Timeout | undefined;
    await Promise.race([
      refreshed,
      new Promise<void>((resolve) => {
        timer = setTimeout(resolve, LIST_WAIT_MS);
      }),
    ]).finally(() => clearTimeout(timer));
    this.prune(await this.targets({ allAccounts: true }));
    return this.values();
  }

  async refresh(input: ProviderAccountUsageRefreshInput): Promise<ProviderAccountUsageSnapshot[]> {
    const targets = await this.targets(input);
    await Promise.all(targets.map((target) => this.fetchTarget(target)));
    this.prune(await this.targets({ allAccounts: true }));
    return this.values();
  }

  /** Uses the completion read only as a fallback for missing or stale live Claude quotas. */
  async refreshAfterClaudeTurn(
    account: Pick<AccountUsageUpdate, 'providerInstanceId' | 'accountId'>,
  ): Promise<void> {
    if (this.closed || !this.providers.accountExists(account.providerInstanceId, account.accountId))
      return;
    await this.fetchTarget({ ...account, provider: 'claude' }, true);
  }

  async close(): Promise<void> {
    this.closed = true;
    if (this.timer) clearInterval(this.timer);
    this.lifetime.abort();
    await this.queueTail;
  }

  consumeCodexReset(input: CodexResetCreditConsumeInput): Promise<CodexResetCreditConsumeResult> {
    const key = this.key(input);
    const existing = this.resetTasks.get(key);
    if (existing) return existing;
    const queued = this.queueTail.then(() => this.runConsumeCodexReset(input));
    this.queueTail = queued.then(
      () => undefined,
      () => undefined,
    );
    let tracked: Promise<CodexResetCreditConsumeResult>;
    tracked = queued.finally(() => {
      if (this.resetTasks.get(key) === tracked) this.resetTasks.delete(key);
    });
    this.resetTasks.set(key, tracked);
    return tracked;
  }

  /** Applies live Codex limits without an extra request or losing reset-credit metadata. */
  ingestCodexRateLimits(update: AccountUsageUpdate): boolean {
    if (this.closed || !this.providers.accountExists(update.providerInstanceId, update.accountId))
      return false;
    const limits = record(record(update.payload.params)?.rateLimits);
    if (!limits) return false;
    const { session, weekly } = codexWindows(limits);
    const target: UsageTarget = {
      providerInstanceId: update.providerInstanceId,
      accountId: update.accountId,
      provider: 'codex',
    };
    const previous = this.snapshots.get(this.key(target));
    this.publish(
      ProviderAccountUsageSnapshotSchema.parse({
        ...(previous ?? this.empty(target)),
        ...target,
        status: 'ok',
        session,
        weekly,
        resetCredits: previous?.resetCredits
          ? withOfferRevision(previous.resetCredits, session, weekly)
          : null,
        updatedAt: new Date(this.now()).toISOString(),
        error: null,
      }),
    );
    return true;
  }

  /** Applies account-bound Claude usage emitted by a running Claude Code session. */
  ingestClaudeStatusLine(update: AccountUsageUpdate): boolean {
    if (this.closed || !this.providers.accountExists(update.providerInstanceId, update.accountId))
      return false;
    const limits = record(update.payload.rate_limits);
    const freshSession = claudeWindow(limits?.five_hour, 300);
    const freshWeekly = claudeWindow(limits?.seven_day, 10_080);
    if (!freshSession && !freshWeekly) return false;

    const target: UsageTarget = {
      providerInstanceId: update.providerInstanceId,
      accountId: update.accountId,
      provider: 'claude',
    };
    const key = this.key(target);
    const previous = this.snapshots.get(key);
    const session = freshSession ?? previous?.session ?? null;
    const weekly = freshWeekly ?? previous?.weekly ?? null;
    const now = this.now();
    // Identical values still confirm freshness, even when their publication is deduplicated.
    this.lastClaudeStatusLineReceivedAt.set(key, now);
    if (
      previous?.status === 'ok' &&
      now - (this.lastLiveClaudeUpdate.get(key) ?? -Infinity) < LIVE_CLAUDE_DEDUPE_MS &&
      sameWindow(previous.session, session) &&
      sameWindow(previous.weekly, weekly)
    )
      return false;

    this.lastLiveClaudeUpdate.set(key, now);
    this.publish(
      ProviderAccountUsageSnapshotSchema.parse({
        ...(previous ?? this.empty(target)),
        ...target,
        status: 'ok',
        session,
        weekly,
        updatedAt: new Date(now).toISOString(),
        error: null,
      }),
    );
    return true;
  }

  private async refreshStale(maxAgeMs: number): Promise<void> {
    if (this.closed) return;
    const targets = await this.targets({});
    await this.refreshTargetsIfStale(targets, maxAgeMs);
  }

  private async refreshTargetsIfStale(targets: UsageTarget[], maxAgeMs: number): Promise<void> {
    const now = this.now();
    await Promise.all(
      targets.map((target) => {
        const current = this.snapshots.get(this.key(target));
        return !current || now - Date.parse(current.updatedAt) >= maxAgeMs
          ? this.fetchTarget(target)
          : Promise.resolve(current);
      }),
    );
  }

  private async targets(input: ProviderAccountUsageRefreshInput): Promise<UsageTarget[]> {
    const states = await this.accounts.list();
    return states
      .filter(
        (state) =>
          !input.providerInstanceId || state.providerInstanceId === input.providerInstanceId,
      )
      .flatMap((state): UsageTarget[] => {
        const ids = input.allAccounts
          ? [null, ...state.accounts.map(({ accountId }) => accountId)]
          : input.accountId !== undefined
            ? [input.accountId]
            : [state.activeAccountId];
        return ids.map((accountId) => ({
          providerInstanceId: state.providerInstanceId,
          accountId,
          provider: state.provider,
        }));
      });
  }

  private async runConsumeCodexReset(
    input: CodexResetCreditConsumeInput,
  ): Promise<CodexResetCreditConsumeResult> {
    const state = (await this.accounts.list()).find(
      ({ providerInstanceId }) => providerInstanceId === input.providerInstanceId,
    );
    const target: UsageTarget = {
      providerInstanceId: input.providerInstanceId,
      accountId: input.accountId,
      provider: 'codex',
    };
    if (
      !state ||
      state.provider !== 'codex' ||
      !this.providers.accountExists(input.providerInstanceId, input.accountId)
    )
      return CodexResetCreditConsumeResultSchema.parse({
        status: 'rejected',
        reason: 'accountMissing',
        snapshot: this.snapshots.get(this.key(target)) ?? null,
      });
    if (state.activeAccountId !== input.accountId)
      return CodexResetCreditConsumeResultSchema.parse({
        status: 'rejected',
        reason: 'accountChanged',
        snapshot: this.snapshots.get(this.key(target)) ?? null,
      });

    let attempt = this.getResetAttempt(input.providerInstanceId, input.accountId);
    // A retry only replays the same offer; a different offer must not inherit an old request ID.
    if (attempt && attempt.offerRevision !== input.offerRevision) {
      this.deleteResetAttempt(input.providerInstanceId, input.accountId);
      attempt = undefined;
    }
    let current = this.snapshots.get(this.key(target));
    if (!attempt) {
      current = await this.runFetchTarget(target);
      if (!current.resetCredits || current.resetCredits.availableCount <= 0)
        return CodexResetCreditConsumeResultSchema.parse({
          status: 'rejected',
          reason: 'offerUnavailable',
          snapshot: current,
        });
      if (current.resetCredits.offerRevision !== input.offerRevision)
        return CodexResetCreditConsumeResultSchema.parse({
          status: 'rejected',
          reason: 'offerChanged',
          snapshot: current,
        });
    }

    const durableAttempt =
      attempt ??
      this.saveResetAttempt({
        providerInstanceId: input.providerInstanceId,
        accountId: input.accountId,
        requestId: randomUUID(),
        offerRevision: input.offerRevision,
        createdAt: new Date(this.now()).toISOString(),
      });
    let outcome: CodexResetCreditOutcome;
    try {
      outcome = await consumeCodexResetCredit(
        this.accounts.codexHome(input.providerInstanceId, input.accountId),
        durableAttempt.requestId,
        this.request,
        this.lifetime.signal,
      );
    } catch (error) {
      // Only ambiguous failures keep the request ID; a definite rejection cannot have redeemed.
      if (error instanceof CodexResetRequestError && !error.retryable)
        this.deleteResetAttempt(input.providerInstanceId, input.accountId);
      throw error;
    }
    this.deleteResetAttempt(input.providerInstanceId, input.accountId);
    const snapshot = await this.runFetchTarget(target);
    return CodexResetCreditConsumeResultSchema.parse({ status: 'completed', outcome, snapshot });
  }

  private getResetAttempt(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): StoredCodexResetAttempt | undefined {
    return (
      this.resetAttemptStorage?.getCodexResetAttempt(providerInstanceId, accountId) ??
      this.volatileResetAttempts.get(this.key({ providerInstanceId, accountId }))
    );
  }

  private saveResetAttempt(attempt: StoredCodexResetAttempt): StoredCodexResetAttempt {
    this.resetAttemptStorage?.saveCodexResetAttempt(attempt);
    this.volatileResetAttempts.set(this.key(attempt), attempt);
    return attempt;
  }

  private deleteResetAttempt(
    providerInstanceId: ProviderInstanceId,
    accountId: ProviderAccountId | null,
  ): void {
    this.resetAttemptStorage?.deleteCodexResetAttempt(providerInstanceId, accountId);
    this.volatileResetAttempts.delete(this.key({ providerInstanceId, accountId }));
  }

  private fetchTarget(
    target: UsageTarget,
    skipRecentClaudeUsage = false,
  ): Promise<ProviderAccountUsageSnapshot> {
    const key = this.key(target);
    const existing = this.tasks.get(key);
    if (existing) {
      if (!skipRecentClaudeUsage) {
        existing.skipRecentClaudeUsage = false;
        // A completed skip cannot satisfy a later explicit read; wait for its cleanup first.
        if (existing.skipped) return existing.promise.then(() => this.fetchTarget(target));
      }
      return existing.promise;
    }
    let task: UsageFetchTask;
    const queued = this.queueTail.then(() => {
      const previous = this.snapshots.get(key);
      // Check when dequeued so incoming live data and explicit refreshes both take effect.
      if (
        !this.closed &&
        task.skipRecentClaudeUsage &&
        target.provider === 'claude' &&
        previous?.status === 'ok' &&
        this.now() - (this.lastClaudeStatusLineReceivedAt.get(key) ?? -Infinity) <
          CLAUDE_TURN_REFRESH_AGE_MS
      ) {
        task.skipped = true;
        return previous;
      }
      return this.runFetchTarget(target);
    });
    this.queueTail = queued.then(
      () => undefined,
      () => undefined,
    );
    const tracked = queued.finally(() => {
      if (this.tasks.get(key) === task) this.tasks.delete(key);
    });
    task = { promise: tracked, skipRecentClaudeUsage, skipped: false };
    this.tasks.set(key, task);
    return tracked;
  }

  private async runFetchTarget(target: UsageTarget): Promise<ProviderAccountUsageSnapshot> {
    const key = this.key(target);
    const previous = this.snapshots.get(key);
    if (this.closed) return previous ?? this.empty(target, 'unavailable');
    const signal = this.lifetime.signal;
    const startedAt = this.now();
    this.publish({
      // Only keep verified data visible while refreshing; failed quotas must not reappear.
      ...(previous?.status === 'ok' ? previous : this.empty(target)),
      status: 'fetching',
      // Preserve the last failure during retries so the UI keeps its unavailable state.
      error:
        previous?.status === 'error' || previous?.status === 'unavailable'
          ? (previous.error ?? 'Account usage is unavailable.')
          : null,
    });
    try {
      const snapshot = await (target.provider === 'codex'
        ? this.fetchCodex(target, signal)
        : this.fetchClaude(target, signal));
      const current = this.snapshots.get(key);
      if (current?.status === 'ok' && Date.parse(current.updatedAt) >= startedAt) {
        if (target.provider !== 'codex') return current;
        // Live limits win the race, while the read can still fill plan and credit metadata.
        const merged = {
          ...current,
          planType: snapshot.planType ?? current.planType,
          resetCredits: snapshot.resetCredits
            ? withOfferRevision(snapshot.resetCredits, current.session, current.weekly)
            : current.resetCredits,
        };
        this.publish(merged);
        return merged;
      }
      this.publish(snapshot);
      return snapshot;
    } catch {
      const current = this.snapshots.get(key);
      if (current?.status === 'ok' && Date.parse(current.updatedAt) >= startedAt) return current;
      const snapshot = ProviderAccountUsageSnapshotSchema.parse({
        ...(previous ?? this.empty(target)),
        status: 'error',
        error: 'Could not refresh account usage.',
        updatedAt: previous?.updatedAt ?? new Date(this.now()).toISOString(),
      });
      this.publish(snapshot);
      return snapshot;
    }
  }

  private async fetchCodex(
    target: UsageTarget,
    signal: AbortSignal,
  ): Promise<ProviderAccountUsageSnapshot> {
    const adapter = this.providers.getCodex(target.providerInstanceId, target.accountId);
    const [limitsValue, usageValue] = await untilAborted(
      Promise.all([adapter.accountRateLimits(), adapter.accountUsage().catch(() => null)]),
      signal,
    );
    const wrapper = record(limitsValue);
    const { session, weekly } = codexWindows(wrapper?.rateLimits);
    let creditDetails = codexResetCreditDetails(wrapper?.rateLimitResetCredits);
    if (
      !creditDetails ||
      (creditDetails.availableCount > 0 &&
        (creditDetails.availableCredits.length < creditDetails.availableCount ||
          creditDetails.nextExpiresAt === null))
    ) {
      try {
        creditDetails =
          (await fetchCodexResetCreditDetails(
            this.accounts.codexHome(target.providerInstanceId, target.accountId),
            this.request,
            signal,
          )) ?? creditDetails;
      } catch {
        /* The private detail endpoint is optional; retain app-server data when it drifts. */
      }
    }
    return ProviderAccountUsageSnapshotSchema.parse({
      ...target,
      status: 'ok',
      session,
      weekly,
      planType: findString(usageValue, new Set(['planType', 'plan_type'])),
      resetCredits: creditDetails ? withOfferRevision(creditDetails, session, weekly) : null,
      updatedAt: new Date(this.now()).toISOString(),
      error: null,
    });
  }

  private async fetchClaude(
    target: UsageTarget,
    signal: AbortSignal,
  ): Promise<ProviderAccountUsageSnapshot> {
    const credential = await this.accounts.claudeCredential(
      target.providerInstanceId,
      target.accountId,
    );
    if (!credential.raw) return this.empty(target, 'unavailable', 'Account is not signed in.');
    const oauth = parseClaudeOauth(credential.raw);
    if (!oauth) return this.empty(target, 'unavailable', 'Account credentials are unavailable.');
    // Claude Code owns the rotating refresh token; refreshing here would sign its sessions out.
    const expiresAt = number(oauth.expiresAt);
    if (expiresAt !== undefined && this.now() >= expiresAt)
      throw new Error('Claude access token has expired.');
    const accessToken = text(oauth.accessToken);
    if (!accessToken)
      return this.empty(target, 'unavailable', 'Account credentials are unavailable.');
    const response = await this.request(CLAUDE_USAGE_URL, {
      headers: {
        Authorization: `Bearer ${accessToken}`,
        'anthropic-beta': 'oauth-2025-04-20',
        'User-Agent': 'claude-code/2.1.0',
      },
      signal: AbortSignal.any([signal, AbortSignal.timeout(REQUEST_TIMEOUT_MS)]),
    });
    if (!response.ok) throw new Error(`Claude usage request failed (${response.status}).`);
    const value = record(await response.json());
    return ProviderAccountUsageSnapshotSchema.parse({
      ...target,
      status: 'ok',
      session: claudeWindow(value?.five_hour, 300),
      weekly: claudeWindow(value?.seven_day, 10_080),
      planType: null,
      resetCredits: null,
      updatedAt: new Date(this.now()).toISOString(),
      error: null,
    });
  }

  private empty(
    target: UsageTarget,
    status: ProviderAccountUsageSnapshot['status'] = 'fetching',
    error: string | null = null,
  ): ProviderAccountUsageSnapshot {
    return ProviderAccountUsageSnapshotSchema.parse({
      ...target,
      status,
      session: null,
      weekly: null,
      planType: null,
      resetCredits: null,
      updatedAt: new Date(this.now()).toISOString(),
      error,
    });
  }

  private publish(snapshot: ProviderAccountUsageSnapshot): void {
    this.snapshots.set(this.key(snapshot), snapshot);
    this.events.publish({
      eventId: randomUUID(),
      type: 'provider.accountUsage.updated',
      createdAt: new Date(this.now()).toISOString(),
      provider: snapshot.provider,
      providerInstanceId: snapshot.providerInstanceId,
      payload: { snapshot },
    });
  }

  private prune(targets: UsageTarget[]): void {
    const valid = new Set(targets.map((target) => this.key(target)));
    for (const key of this.snapshots.keys()) {
      if (valid.has(key)) continue;
      this.snapshots.delete(key);
      this.lastLiveClaudeUpdate.delete(key);
      this.lastClaudeStatusLineReceivedAt.delete(key);
    }
    for (const key of this.volatileResetAttempts.keys()) {
      if (!valid.has(key)) this.volatileResetAttempts.delete(key);
    }
  }

  private values(): ProviderAccountUsageSnapshot[] {
    return [...this.snapshots.values()].toSorted((left, right) =>
      `${left.providerInstanceId}:${left.accountId ?? ''}`.localeCompare(
        `${right.providerInstanceId}:${right.accountId ?? ''}`,
      ),
    );
  }

  private key(target: Pick<UsageTarget, 'providerInstanceId' | 'accountId'>): string {
    return `${target.providerInstanceId}\0${target.accountId ?? 'system'}`;
  }
}
