/** Identifies the native exclusive-writer conflict without hiding unrelated errors. */
export function isChatWriterConflict(value: unknown): boolean {
  const message = value instanceof Error ? value.message : typeof value === 'string' ? value : '';
  return /\balready has an active writer\b/i.test(message);
}
