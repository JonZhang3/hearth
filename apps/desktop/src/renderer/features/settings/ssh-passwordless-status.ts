import type { SshPasswordlessAuthorization } from '@hearth/contracts';

/** Records are ordered by their latest operation; progress takes precedence over an enabled key. */
export function selectSshPasswordlessStatus(
  authorizations: readonly SshPasswordlessAuthorization[],
  hostId: string,
): SshPasswordlessAuthorization | undefined {
  const owned = authorizations.filter((entry) => entry.connectionProfileId === hostId);
  return (
    owned.findLast((entry) => entry.status === 'configuring' || entry.status === 'revoking') ??
    owned.findLast((entry) => entry.enabled && entry.status === 'configured') ??
    owned.at(-1)
  );
}
