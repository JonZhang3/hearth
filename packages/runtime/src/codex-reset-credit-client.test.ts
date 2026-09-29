import { describe, expect, test } from 'bun:test';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  consumeCodexResetCredit,
  fetchCodexResetCreditDetails,
  parseCodexResetCreditDetails,
} from './codex-reset-credit-client.ts';

describe('Codex reset credit client', () => {
  test('normalizes only available credits and sorts them by expiry', () => {
    expect(
      parseCodexResetCreditDetails({
        available_count: 2,
        credits: [
          {
            status: 'available',
            granted_at: '2026-09-01T00:00:00Z',
            expires_at: '2026-10-03T00:00:00Z',
          },
          { status: 'used', granted_at: '2026-08-01T00:00:00Z', expires_at: null },
          {
            status: 'AVAILABLE',
            granted_at: '1788307200',
            expires_at: '2026-10-01T00:00:00Z',
          },
        ],
      }),
    ).toEqual({
      availableCount: 2,
      nextExpiresAt: '2026-10-01T00:00:00.000Z',
      availableCredits: [
        {
          grantedAt: '2026-09-02T00:00:00.000Z',
          expiresAt: '2026-10-01T00:00:00.000Z',
        },
        {
          grantedAt: '2026-09-01T00:00:00.000Z',
          expiresAt: '2026-10-03T00:00:00.000Z',
        },
      ],
    });
  });

  test('uses the selected Codex home and sends the exact idempotent consume payload', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-codex-reset-'));
    mkdirSync(directory, { recursive: true });
    writeFileSync(
      join(directory, 'auth.json'),
      JSON.stringify({ tokens: { access_token: 'secret-token', account_id: 'account-1' } }),
    );
    const calls: Array<{ url: string; init?: RequestInit }> = [];
    const request = (async (input: string | URL | Request, init?: RequestInit) => {
      calls.push({ url: String(input), init });
      if (String(input).endsWith('/consume'))
        return new Response(JSON.stringify({ code: 'already_redeemed' }), { status: 200 });
      return new Response(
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
      );
    }) as typeof fetch;
    try {
      expect(await fetchCodexResetCreditDetails(directory, request)).toMatchObject({
        availableCount: 1,
      });
      expect(await consumeCodexResetCredit(directory, 'redeem-1', request)).toBe('alreadyRedeemed');
      expect(calls[1]?.url).toEndWith('/rate-limit-reset-credits/consume');
      expect(new Headers(calls[1]?.init?.headers).get('authorization')).toBe('Bearer secret-token');
      expect(new Headers(calls[1]?.init?.headers).get('chatgpt-account-id')).toBe('account-1');
      expect(calls[1]?.init?.body).toBe(JSON.stringify({ redeem_request_id: 'redeem-1' }));
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});
