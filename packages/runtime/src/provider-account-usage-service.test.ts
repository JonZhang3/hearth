import {
  ProviderAccountIdSchema,
  ProviderAccountUsageSnapshotSchema,
  ProviderInstanceIdSchema,
  RuntimeInstanceIdSchema,
  type ProviderAccountState,
} from '@hearth/contracts';
import { describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { RuntimeEventBus } from './event-bus.ts';
import type { ProviderAccountService } from './provider-account-service.ts';
import { ProviderAccountUsageService } from './provider-account-usage-service.ts';
import type { ProviderRegistry } from './provider-registry.ts';

const runtimeId = RuntimeInstanceIdSchema.parse('runtime-usage-test');

function accountState(
  provider: 'codex' | 'claude',
  activeAccountId: ReturnType<typeof ProviderAccountIdSchema.parse> | null,
): ProviderAccountState {
  const providerInstanceId = ProviderInstanceIdSchema.parse(`${provider}-default`);
  return {
    providerInstanceId,
    provider,
    activeAccountId,
    systemDefault: { authStatus: 'authenticated', email: 'system@example.com', label: null },
    accounts: activeAccountId
      ? [
          {
            accountId: activeAccountId,
            providerInstanceId,
            provider,
            email: 'managed@example.com',
            organizationId: null,
            organizationName: null,
            workspaceId: null,
            workspaceName: null,
            authStatus: 'authenticated',
            createdAt: '2026-09-29T00:00:00.000Z',
            updatedAt: '2026-09-29T00:00:00.000Z',
            lastAuthenticatedAt: '2026-09-29T00:00:00.000Z',
          },
        ]
      : [],
  };
}

describe('ProviderAccountUsageService', () => {
  test('reads active Codex usage and lazily loads every account', async () => {
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    const state = accountState('codex', accountId);
    const requested: Array<string | null> = [];
    const providers = {
      getCodex(_instanceId: unknown, requestedAccountId: typeof accountId | null) {
        requested.push(requestedAccountId);
        return {
          accountRateLimits: async () => ({
            rateLimits: {
              secondary: { usedPercent: 51, windowDurationMins: 10_080, resetsAt: 1_800_000_000 },
              primary: { usedPercent: 42, windowDurationMins: 300, resetsAt: 1_700_000_000 },
            },
            rateLimitResetCredits: {
              availableCount: 2,
              nextExpiresAt: '2026-10-01T00:00:00.000Z',
              credits: [
                {
                  status: 'available',
                  grantedAt: '2026-09-01T00:00:00.000Z',
                  expiresAt: '2026-10-01T00:00:00.000Z',
                },
                {
                  status: 'available',
                  grantedAt: '2026-09-02T00:00:00.000Z',
                  expiresAt: '2026-10-02T00:00:00.000Z',
                },
              ],
            },
          }),
          accountUsage: async () => ({ account: { planType: 'pro' } }),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = {
      list: async () => [state],
    } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
    );

    const active = await service.list();
    expect(requested).toEqual([accountId]);
    expect(active.find((snapshot) => snapshot.accountId === accountId)).toMatchObject({
      status: 'ok',
      planType: 'pro',
      resetCredits: {
        availableCount: 2,
        nextExpiresAt: '2026-10-01T00:00:00.000Z',
        availableCredits: [
          { expiresAt: '2026-10-01T00:00:00.000Z' },
          { expiresAt: '2026-10-02T00:00:00.000Z' },
        ],
      },
      session: { usedPercent: 42, windowMinutes: 300 },
      weekly: { usedPercent: 51, windowMinutes: 10_080 },
    });

    const all = await service.refresh({ allAccounts: true });
    expect(requested).toEqual([accountId, null, accountId]);
    expect(all.map(({ accountId: id }) => id)).toEqual([null, accountId]);
  });

  test('does not invent a five-hour Codex window when the provider omits it', async () => {
    const state = accountState('codex', null);
    const providers = {
      getCodex() {
        return {
          accountRateLimits: async () => ({
            rateLimits: {
              primary: {
                usedPercent: 50,
                windowDurationMins: 10_080,
                resetsAt: 1_800_000_000,
              },
            },
          }),
          accountUsage: async () => ({}),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = {
      list: async () => [state],
    } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
    );

    const [snapshot] = await service.list();
    expect(snapshot).toMatchObject({
      status: 'ok',
      session: null,
      weekly: { usedPercent: 50, windowMinutes: 10_080 },
    });
  });

  test('fills reset-credit details from the backend when app-server omits them', async () => {
    const state = accountState('codex', null);
    const directory = mkdtempSync(join(tmpdir(), 'hearth-codex-reset-details-'));
    writeFileSync(
      join(directory, 'auth.json'),
      JSON.stringify({ tokens: { access_token: 'access-token', account_id: 'account-id' } }),
    );
    const providers = {
      getCodex() {
        return {
          accountRateLimits: async () => ({ rateLimits: {} }),
          accountUsage: async () => ({}),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = {
      list: async () => [state],
      codexHome: () => directory,
    } as unknown as ProviderAccountService;
    const request = (async (_input: string | URL | Request, _init?: RequestInit) =>
      new Response(
        JSON.stringify({
          available_count: 1,
          credits: [
            {
              status: 'available',
              granted_at: '2026-09-01T00:00:00Z',
              expires_at: '2026-10-01T00:00:00Z',
            },
          ],
        }),
        { status: 200 },
      )) as typeof fetch;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
      request,
    );

    try {
      const [snapshot] = await service.list();
      expect(snapshot?.resetCredits).toMatchObject({
        availableCount: 1,
        nextExpiresAt: '2026-10-01T00:00:00.000Z',
        availableCredits: [
          {
            grantedAt: '2026-09-01T00:00:00.000Z',
            expiresAt: '2026-10-01T00:00:00.000Z',
          },
        ],
      });
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('retains verified quotas during refresh without reviving failed data on retry', async () => {
    const state = accountState('claude', null);
    let fail = false;
    const events = new RuntimeEventBus(runtimeId);
    const fetching: Array<unknown> = [];
    events.on(({ event }) => {
      if (event.type !== 'provider.accountUsage.updated') return;
      const snapshot = ProviderAccountUsageSnapshotSchema.parse(event.payload.snapshot);
      if (snapshot.status === 'fetching') fetching.push(snapshot);
    });
    const accounts = {
      list: async () => [state],
      claudeCredential: async () => ({
        raw: JSON.stringify({ claudeAiOauth: { accessToken: 'test-access' } }),
      }),
    } as unknown as ProviderAccountService;
    const request = (async () => {
      if (fail) throw new Error('offline');
      return Response.json({ five_hour: { utilization: 35, resets_at: '2026-10-17T00:00:00Z' } });
    }) as unknown as typeof fetch;
    const service = new ProviderAccountUsageService(
      {} as ProviderRegistry,
      accounts,
      events,
      request,
    );
    const input = { providerInstanceId: state.providerInstanceId, accountId: null };
    try {
      expect((await service.list())[0]).toMatchObject({
        status: 'ok',
        session: { usedPercent: 35 },
      });
      fetching.length = 0;
      await service.refresh(input);
      expect(fetching[0]).toMatchObject({
        status: 'fetching',
        error: null,
        session: { usedPercent: 35 },
      });
      fail = true;
      expect((await service.refresh(input))[0]).toMatchObject({ status: 'error' });
      fetching.length = 0;
      await service.refresh(input);
      expect(fetching[0]).toMatchObject({
        status: 'fetching',
        session: null,
        weekly: null,
        resetCredits: null,
        error: 'Could not refresh account usage.',
      });
      fail = false;
      expect((await service.refresh(input))[0]).toMatchObject({
        status: 'ok',
        error: null,
        session: { usedPercent: 35 },
      });
    } finally {
      await service.close();
    }
  });

  test('preserves unavailable feedback while retrying an unsigned account', async () => {
    const state = accountState('claude', null);
    const events = new RuntimeEventBus(runtimeId);
    const fetching: Array<unknown> = [];
    events.on(({ event }) => {
      if (event.type !== 'provider.accountUsage.updated') return;
      const snapshot = ProviderAccountUsageSnapshotSchema.parse(event.payload.snapshot);
      if (snapshot.status === 'fetching') fetching.push(snapshot);
    });
    const accounts = {
      list: async () => [state],
      claudeCredential: async () => ({ raw: null }),
    } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService({} as ProviderRegistry, accounts, events);
    try {
      expect((await service.list())[0]).toMatchObject({ status: 'unavailable' });
      expect(fetching[0]).toMatchObject({ status: 'fetching', error: null });
      fetching.length = 0;
      await service.refresh({ providerInstanceId: state.providerInstanceId, accountId: null });
      expect(fetching[0]).toMatchObject({
        status: 'fetching',
        error: 'Account is not signed in.',
        session: null,
        weekly: null,
      });
    } finally {
      await service.close();
    }
  });

  test('leaves an expired Claude token for Claude Code to rotate', async () => {
    const state = accountState('claude', null);
    let written = false;
    const requests: string[] = [];
    const request = (async (input: string | URL | Request) => {
      requests.push(String(input));
      return new Response('{}', { status: 200 });
    }) as typeof fetch;
    const accounts = {
      list: async () => [state],
      claudeCredential: async () => ({
        raw: JSON.stringify({
          claudeAiOauth: {
            accessToken: 'expired-access',
            refreshToken: 'expired-refresh',
            expiresAt: 0,
          },
        }),
        write: async () => {
          written = true;
        },
      }),
    } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService(
      {} as ProviderRegistry,
      accounts,
      new RuntimeEventBus(runtimeId),
      request,
    );

    const [snapshot] = await service.list();
    expect(requests).toHaveLength(0);
    expect(written).toBe(false);
    expect(snapshot).toMatchObject({ status: 'error', session: null });
  });

  test('refreshes stale active accounts when the app becomes active again', async () => {
    const state = accountState('codex', null);
    let now = Date.parse('2026-09-29T00:00:00.000Z');
    let requests = 0;
    const providers = {
      getCodex() {
        return {
          accountRateLimits: async () => {
            requests += 1;
            return { rateLimits: {} };
          },
          accountUsage: async () => ({}),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = { list: async () => [state] } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
      globalThis.fetch,
      () => now,
    );

    await service.list();
    service.reportActivity({
      visible: false,
      focused: false,
      recentlyInteracted: false,
      scope: 'provider-status',
      ttlMs: 30_000,
      observedAt: new Date(now).toISOString(),
    });
    now += 4 * 60_000;
    service.reportActivity({
      visible: true,
      focused: true,
      recentlyInteracted: true,
      scope: 'provider-status',
      ttlMs: 30_000,
      observedAt: new Date(now).toISOString(),
    });
    await Bun.sleep(0);
    expect(requests).toBe(1);

    service.reportActivity({
      visible: false,
      focused: false,
      recentlyInteracted: false,
      scope: 'provider-status',
      ttlMs: 30_000,
      observedAt: new Date(now).toISOString(),
    });
    now += 2 * 60_000;
    service.reportActivity({
      visible: true,
      focused: true,
      recentlyInteracted: true,
      scope: 'provider-status',
      ttlMs: 30_000,
      observedAt: new Date(now).toISOString(),
    });
    await Bun.sleep(0);
    await Bun.sleep(0);
    expect(requests).toBe(2);
  });

  test('serializes quota requests across accounts while reusing per-account tasks', async () => {
    const accountId = ProviderAccountIdSchema.parse('bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb');
    const state = accountState('codex', accountId);
    let concurrent = 0;
    let maxConcurrent = 0;
    let requests = 0;
    const providers = {
      getCodex() {
        return {
          accountRateLimits: async () => {
            requests += 1;
            concurrent += 1;
            maxConcurrent = Math.max(maxConcurrent, concurrent);
            await Bun.sleep(5);
            concurrent -= 1;
            return { rateLimits: {} };
          },
          accountUsage: async () => ({}),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = { list: async () => [state] } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
    );

    await Promise.all([
      service.refresh({ allAccounts: true }),
      service.refresh({ allAccounts: true }),
    ]);
    expect(requests).toBe(2);
    expect(maxConcurrent).toBe(1);
  });

  test('ingests account-bound Claude statusline windows and dedupes identical data for 30 seconds', () => {
    const state = accountState('claude', null);
    let now = Date.parse('2026-09-29T00:00:00.000Z');
    const events = new RuntimeEventBus(runtimeId);
    const snapshots: unknown[] = [];
    events.on((envelope) => {
      if (envelope.event.type === 'provider.accountUsage.updated')
        snapshots.push(envelope.event.payload.snapshot);
    });
    const service = new ProviderAccountUsageService(
      {
        accountExists: () => true,
      } as unknown as ProviderRegistry,
      { list: async () => [state] } as unknown as ProviderAccountService,
      events,
      globalThis.fetch,
      () => now,
    );
    const update = {
      providerInstanceId: state.providerInstanceId,
      accountId: null,
      payload: {
        rate_limits: {
          five_hour: { used_percentage: 37, resets_at: 1_800_000_000 },
          seven_day: { used_percentage: 41, resets_at: 1_900_000_000 },
        },
      },
    };

    expect(service.ingestClaudeStatusLine(update)).toBeTrue();
    now += 20_000;
    expect(service.ingestClaudeStatusLine(update)).toBeFalse();
    now += 11_000;
    expect(service.ingestClaudeStatusLine(update)).toBeTrue();
    expect(snapshots).toHaveLength(2);
    expect(snapshots.at(-1)).toMatchObject({
      status: 'ok',
      session: { usedPercent: 37, windowMinutes: 300 },
      weekly: { usedPercent: 41, windowMinutes: 10_080 },
    });
  });

  test('persists and reuses one reset id after an ambiguous network failure', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-reset-usage-'));
    writeFileSync(
      join(directory, 'auth.json'),
      JSON.stringify({ tokens: { access_token: 'access', account_id: 'account' } }),
    );
    const state = accountState('codex', null);
    let consumed = false;
    const providers = {
      accountExists: () => true,
      getCodex() {
        return {
          accountRateLimits: async () => ({
            rateLimits: {},
            rateLimitResetCredits: consumed
              ? { availableCount: 0 }
              : {
                  availableCount: 1,
                  nextExpiresAt: '2026-10-01T00:00:00.000Z',
                  credits: [
                    {
                      status: 'available',
                      grantedAt: '2026-09-01T00:00:00.000Z',
                      expiresAt: '2026-10-01T00:00:00.000Z',
                    },
                  ],
                },
          }),
          accountUsage: async () => ({}),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = {
      list: async () => [state],
      codexHome: () => directory,
    } as unknown as ProviderAccountService;
    let stored:
      | {
          providerInstanceId: typeof state.providerInstanceId;
          accountId: null;
          requestId: string;
          offerRevision: string;
          createdAt: string;
        }
      | undefined;
    const storage = {
      getCodexResetAttempt: () => stored,
      saveCodexResetAttempt: (attempt: NonNullable<typeof stored>) => {
        stored = attempt;
      },
      deleteCodexResetAttempt: () => {
        stored = undefined;
      },
    };
    const requestIds: string[] = [];
    let calls = 0;
    const request = (async (_input: string | URL | Request, init?: RequestInit) => {
      calls += 1;
      requestIds.push(JSON.parse(String(init?.body)).redeem_request_id);
      if (calls === 1) throw new Error('connection closed after upload');
      consumed = true;
      return new Response(JSON.stringify({ code: 'reset' }), { status: 200 });
    }) as typeof fetch;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
      request,
      Date.now,
      storage,
    );
    try {
      const [snapshot] = await service.list();
      const input = {
        providerInstanceId: state.providerInstanceId,
        accountId: null,
        offerRevision: snapshot!.resetCredits!.offerRevision,
      };
      expect(
        await service.consumeCodexReset({ ...input, offerRevision: 'stale-offer' }),
      ).toMatchObject({ status: 'rejected', reason: 'offerChanged' });
      expect(requestIds).toHaveLength(0);
      expect(stored).toBeUndefined();
      await expect(service.consumeCodexReset(input)).rejects.toThrow('connection closed');
      expect(stored?.requestId).toBeTruthy();

      const result = await service.consumeCodexReset(input);
      expect(result).toMatchObject({
        status: 'completed',
        outcome: 'reset',
        snapshot: { resetCredits: { availableCount: 0 } },
      });
      expect(requestIds).toHaveLength(2);
      expect(requestIds[1]).toBe(requestIds[0]);
      expect(stored).toBeUndefined();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('drops a reset id from another offer or a definite rejection', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-reset-usage-'));
    writeFileSync(
      join(directory, 'auth.json'),
      JSON.stringify({ tokens: { access_token: 'access', account_id: 'account' } }),
    );
    const state = accountState('codex', null);
    const providers = {
      accountExists: () => true,
      getCodex() {
        return {
          accountRateLimits: async () => ({
            rateLimits: {},
            rateLimitResetCredits: {
              availableCount: 1,
              nextExpiresAt: '2026-10-01T00:00:00.000Z',
              credits: [{ status: 'available', expiresAt: '2026-10-01T00:00:00.000Z' }],
            },
          }),
          accountUsage: async () => ({}),
        };
      },
    } as unknown as ProviderRegistry;
    const accounts = {
      list: async () => [state],
      codexHome: () => directory,
    } as unknown as ProviderAccountService;
    let stored:
      | {
          providerInstanceId: typeof state.providerInstanceId;
          accountId: null;
          requestId: string;
          offerRevision: string;
          createdAt: string;
        }
      | undefined = {
      providerInstanceId: state.providerInstanceId,
      accountId: null,
      requestId: 'old-request',
      offerRevision: 'old-offer',
      createdAt: '2026-09-01T00:00:00.000Z',
    };
    const storage = {
      getCodexResetAttempt: () => stored,
      saveCodexResetAttempt: (attempt: NonNullable<typeof stored>) => {
        stored = attempt;
      },
      deleteCodexResetAttempt: () => {
        stored = undefined;
      },
    };
    const requestIds: string[] = [];
    const request = (async (_input: string | URL | Request, init?: RequestInit) => {
      requestIds.push(JSON.parse(String(init?.body)).redeem_request_id);
      return new Response('{}', { status: 401 });
    }) as typeof fetch;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
      request,
      Date.now,
      storage,
    );
    try {
      const [snapshot] = await service.list();
      await expect(
        service.consumeCodexReset({
          providerInstanceId: state.providerInstanceId,
          accountId: null,
          offerRevision: snapshot!.resetCredits!.offerRevision,
        }),
      ).rejects.toThrow('(401)');
      expect(requestIds).toHaveLength(1);
      expect(requestIds[0]).not.toBe('old-request');
      expect(stored).toBeUndefined();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('closes without waiting for a stalled Codex app-server read', async () => {
    const state = accountState('codex', null);
    const providers = {
      getCodex: () => ({
        accountRateLimits: () => new Promise(() => undefined),
        accountUsage: () => new Promise(() => undefined),
      }),
    } as unknown as ProviderRegistry;
    const accounts = { list: async () => [state] } as unknown as ProviderAccountService;
    const service = new ProviderAccountUsageService(
      providers,
      accounts,
      new RuntimeEventBus(runtimeId),
    );

    const refreshed = service.refresh({});
    await Bun.sleep(0);
    await service.close();
    expect((await refreshed)[0]).toMatchObject({ status: 'error' });
  });
});
