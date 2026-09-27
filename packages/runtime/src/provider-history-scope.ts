import type { ProviderAccountId, ProviderSession } from '@hearth/contracts';

/**
 * Returns the account scope that owns native history for one Provider.
 * Claude transcripts stay in the shared configuration, so every account sees the same sessions;
 * Codex threads live in each account's isolated home.
 */
export function providerHistoryAccountScope(
  kind: ProviderSession['provider'],
  accountId: ProviderAccountId | null | undefined,
): ProviderAccountId | null {
  return kind === 'codex' ? (accountId ?? null) : null;
}
