/** Recursively searches an unknown Provider payload for objects carrying a string `name` field and
 * maps each one found. No Provider RPC/HTTP response used for resource or status discovery is
 * typed upstream, so every such normalizer needs this same "find named records, wherever they are
 * nested" walk. */
export function collectNamedRecords<T>(
  candidate: unknown,
  map: (name: string, record: Record<string, unknown>) => T | undefined,
): T[] {
  const results: T[] = [];
  const visit = (value: unknown): void => {
    if (Array.isArray(value)) {
      for (const item of value) visit(item);
      return;
    }
    if (!value || typeof value !== 'object') return;
    const record = value as Record<string, unknown>;
    if (typeof record.name === 'string') {
      const mapped = map(record.name, record);
      if (mapped !== undefined) results.push(mapped);
      return;
    }
    for (const item of Object.values(record)) visit(item);
  };
  visit(candidate);
  return results;
}
