/** Keep the receipt when transport loss leaves a side effect unresolved; a known rejection is a new attempt. */
export function isRemoteOperationOutcomeUnknown(reason: unknown): boolean {
  const error = reason as {
    code?: string;
    runtimeError?: { code?: string };
    message?: string;
  } | null;
  const message = error?.message ?? String(reason);
  const code =
    error?.runtimeError?.code ?? error?.code ?? message.match(/\b([A-Z][A-Z0-9_]+):/)?.[1];
  return (
    !code ||
    ['REMOTE_OUTCOME_UNKNOWN', 'SSH_CONNECTION_LOST', 'REMOTE_REQUEST_CANCELED'].includes(code)
  );
}
