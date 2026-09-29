import type { CodexResetCreditOutcome } from '@hearth/contracts';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';

const DETAILS_URL = 'https://chatgpt.com/backend-api/wham/rate-limit-reset-credits';
const CONSUME_URL = `${DETAILS_URL}/consume`;
const REQUEST_TIMEOUT_MS = 30_000;

type Fetch = typeof globalThis.fetch;

export interface CodexResetCreditDetails {
  availableCount: number;
  nextExpiresAt: string | null;
  availableCredits: Array<{ grantedAt: string | null; expiresAt: string | null }>;
}

function record(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

function timestamp(value: unknown): string | null {
  const parsedNumber =
    typeof value === 'string' && value.trim() ? Number(value.trim()) : Number.NaN;
  const raw =
    typeof value === 'number' && Number.isFinite(value)
      ? value < 10_000_000_000
        ? value * 1000
        : value
      : Number.isFinite(parsedNumber)
        ? parsedNumber < 10_000_000_000
          ? parsedNumber * 1000
          : parsedNumber
        : typeof value === 'string' && value.trim()
          ? Date.parse(value)
          : Number.NaN;
  return Number.isFinite(raw) ? new Date(raw).toISOString() : null;
}

/** Normalizes the private backend response without exposing account credentials. */
export function parseCodexResetCreditDetails(value: unknown): CodexResetCreditDetails | null {
  const source = record(value);
  if (!source) return null;
  const credits = Array.isArray(source.credits)
    ? source.credits.flatMap((candidate) => {
        const credit = record(candidate);
        if (String(credit?.status ?? '').toLowerCase() !== 'available') return [];
        return [
          {
            grantedAt: timestamp(credit?.granted_at),
            expiresAt: timestamp(credit?.expires_at),
          },
        ];
      })
    : [];
  credits.sort((left, right) =>
    (left.expiresAt ?? '9999').localeCompare(right.expiresAt ?? '9999'),
  );
  const reported = source.available_count;
  const availableCount =
    typeof reported === 'number' && Number.isFinite(reported)
      ? Math.max(0, Math.floor(reported))
      : credits.length;
  return {
    availableCount,
    nextExpiresAt: credits.find(({ expiresAt }) => expiresAt !== null)?.expiresAt ?? null,
    availableCredits: credits,
  };
}

async function authHeaders(codexHome: string, signal: AbortSignal): Promise<HeadersInit> {
  const auth = record(
    JSON.parse(await readFile(join(codexHome, 'auth.json'), { encoding: 'utf8', signal })),
  );
  const tokens = record(auth?.tokens);
  const accessToken = typeof tokens?.access_token === 'string' ? tokens.access_token : undefined;
  if (!accessToken) throw new Error('Codex account credentials are unavailable.');
  const accountId = typeof tokens?.account_id === 'string' ? tokens.account_id : undefined;
  return {
    Authorization: `Bearer ${accessToken}`,
    'User-Agent': 'codex-cli',
    'OpenAI-Beta': 'codex-1',
    originator: 'Hearth',
    ...(accountId ? { 'ChatGPT-Account-Id': accountId } : {}),
  };
}

async function cancelBody(response: Response): Promise<void> {
  try {
    await response.body?.cancel();
  } catch {
    /* Socket cleanup is best-effort. */
  }
}

export async function fetchCodexResetCreditDetails(
  codexHome: string,
  request: Fetch = globalThis.fetch,
  callerSignal?: AbortSignal,
): Promise<CodexResetCreditDetails | null> {
  const signal = callerSignal
    ? AbortSignal.any([callerSignal, AbortSignal.timeout(REQUEST_TIMEOUT_MS)])
    : AbortSignal.timeout(REQUEST_TIMEOUT_MS);
  const response = await request(DETAILS_URL, {
    headers: await authHeaders(codexHome, signal),
    signal,
  });
  if (!response.ok) {
    await cancelBody(response);
    return null;
  }
  return parseCodexResetCreditDetails(await response.json());
}

/** A consume request the server answered; `retryable` marks answers that may not be final. */
export class CodexResetRequestError extends Error {
  constructor(readonly status: number) {
    super(`Codex reset request failed (${status}).`);
  }

  get retryable(): boolean {
    return this.status === 408 || this.status === 409 || this.status === 429 || this.status >= 500;
  }
}

export async function consumeCodexResetCredit(
  codexHome: string,
  idempotencyKey: string,
  request: Fetch = globalThis.fetch,
  callerSignal?: AbortSignal,
): Promise<CodexResetCreditOutcome> {
  const signal = callerSignal
    ? AbortSignal.any([callerSignal, AbortSignal.timeout(REQUEST_TIMEOUT_MS)])
    : AbortSignal.timeout(REQUEST_TIMEOUT_MS);
  const response = await request(CONSUME_URL, {
    method: 'POST',
    headers: {
      ...(await authHeaders(codexHome, signal)),
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({ redeem_request_id: idempotencyKey }),
    signal,
  });
  if (!response.ok) {
    await cancelBody(response);
    throw new CodexResetRequestError(response.status);
  }
  const code = record(await response.json())?.code;
  switch (code) {
    case 'reset':
      return 'reset';
    case 'nothing_to_reset':
      return 'nothingToReset';
    case 'no_credit':
      return 'noCredit';
    case 'already_redeemed':
      return 'alreadyRedeemed';
    default:
      throw new Error('Codex returned an unknown reset result.');
  }
}
