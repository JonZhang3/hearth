import { type ProviderAccountState, type ProviderAccountUsageSnapshot } from '@hearth/contracts';
import {
  ProviderAccountIdSchema,
  ProviderAccountUsageSnapshotSchema,
  ProviderInstanceIdSchema,
  RuntimeInstanceIdSchema,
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
  test('publishes live Codex quotas for their bound account and rejects removed accounts', async () => {
    const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
    const state = accountState('codex', accountId);
    let exists = true;
    let now = Date.parse('2026-10-17T00:00:00.000Z');
    const events = new RuntimeEventBus(runtimeId);
    const published: ProviderAccountUsageSnapshot[] = [];
    events.on(({ event }) => {
      if (event.type === 'provider.accountUsage.updated')
        published.push(ProviderAccountUsageSnapshotSchema.parse(event.payload.snapshot));
    });
    const service = new ProviderAccountUsageService(
      {
        accountExists: () => exists,
        getCodex: () => ({
          accountRateLimits: async () => ({
            rateLimits: { secondary: { usedPercent: 20, windowDurationMins: 10_080 } },
            rateLimitResetCredits: { availableCount: 0, credits: [] },
          }),
          accountUsage: async () => ({ planType: 'pro' }),
        }),
      } as unknown as ProviderRegistry,
      { list: async () => [state] } as unknown as ProviderAccountService,
      events,
      globalThis.fetch,
      () => now,
    );
    const [initial] = await service.refresh({});
    now += 1_000;
    const update = {
      providerInstanceId: state.providerInstanceId,
      accountId,
      payload: {
        params: {
          rateLimits: {
            primary: { usedPercent: 35, windowDurationMins: 300 },
            secondary: { usedPercent: 55, windowDurationMins: 10_080 },
          },
        },
      },
    };
    expect(service.ingestCodexRateLimits(update)).toBeTrue();
    expect(published.at(-1)).toMatchObject({
      accountId,
      status: 'ok',
      session: { usedPercent: 35 },
      weekly: { usedPercent: 55 },
      planType: 'pro',
      resetCredits: { availableCount: 0 },
    });
    expect(published.at(-1)!.resetCredits!.offerRevision).not.toBe(
      initial!.resetCredits!.offerRevision,
    );
    expect(service.ingestCodexRateLimits({ ...update, payload: {} })).toBeFalse();
    exists = false;
    expect(service.ingestCodexRateLimits(update)).toBeFalse();
    const count = published.length;
    await service.close();
    exists = true;
    expect(service.ingestCodexRateLimits(update)).toBeFalse();
    expect(published).toHaveLength(count);
  });

  test('keeps live Codex limits when an older quota request finishes later', async () => {
    const state = accountState('codex', null);
    let now = Date.parse('2026-10-17T00:00:00.000Z');
    let finish!: (value: unknown) => void;
    const read = new Promise((resolve) => {
      finish = resolve;
    });
    const service = new ProviderAccountUsageService(
      {
        accountExists: () => true,
        getCodex: () => ({
          accountRateLimits: () => read,
          accountUsage: async () => ({ planType: 'pro' }),
        }),
      } as unknown as ProviderRegistry,
      { list: async () => [state] } as unknown as ProviderAccountService,
      new RuntimeEventBus(runtimeId),
      globalThis.fetch,
      () => now,
    );
    const pending = service.refresh({});
    await Bun.sleep(0);
    now += 1_000;
    service.ingestCodexRateLimits({
      providerInstanceId: state.providerInstanceId,
      accountId: null,
      payload: {
        params: { rateLimits: { primary: { usedPercent: 42, windowDurationMins: 300 } } },
      },
    });
    finish({
      rateLimits: { primary: { usedPercent: 20, windowDurationMins: 300 } },
      rateLimitResetCredits: { availableCount: 0, credits: [] },
    });
    expect((await pending)[0]).toMatchObject({
      status: 'ok',
      session: { usedPercent: 42 },
      planType: 'pro',
      resetCredits: { availableCount: 0 },
    });
    await service.close();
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
});
