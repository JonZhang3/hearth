import type { ProviderWebSearch } from '@hearth/contracts';

function record(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : undefined;
}

function text(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value.trim() : undefined;
}

/** Only website URLs become interactive links; provider references remain plain text. */
export function webSearchUrl(value: unknown): string | undefined {
  const source = text(value);
  if (!source) return undefined;
  try {
    const url = new URL(source);
    return ['https:', 'http:'].includes(url.protocol) && !url.username && !url.password
      ? source
      : undefined;
  } catch {
    return undefined;
  }
}

/** Recovers Codex web items identically for new events and persisted raw history. */
export function normalizeProviderWebSearch(value: unknown): ProviderWebSearch | undefined {
  const item = record(value);
  if (item?.type !== 'webSearch') return undefined;
  const action = record(item.action);
  // A native start can contain only an ID, an empty query and action 'other'.
  // Do not call it a search until the provider identifies the operation.
  const operation =
    action?.type === 'openPage' || action?.type === 'findInPage'
      ? action.type
      : action?.type === 'search' ||
          text(item.query) ||
          text(action?.query) ||
          (Array.isArray(action?.queries) && action.queries.some(text))
        ? 'search'
        : 'unknown';
  const queries =
    operation === 'search'
      ? [
          ...new Set(
            (Array.isArray(action?.queries) ? action.queries : [])
              .map(text)
              .filter((query): query is string => Boolean(query)),
          ),
        ]
      : [];
  if (operation === 'search' && !queries.length) {
    const query = text(action?.query) ?? text(item.query);
    if (query) queries.push(query);
  }
  const url = text(action?.url) ?? (operation === 'openPage' ? text(item.query) : undefined);
  const pattern = text(action?.pattern);
  const results = Array.isArray(item.results)
    ? item.results.flatMap((value) => {
        const result = record(value);
        if (!result) return [];
        const url = text(result.url);
        const title = text(result.title) ?? url;
        if (!title) return [];
        const snippet = text(result.snippet);
        return [{ title, ...(url ? { url } : {}), ...(snippet ? { snippet } : {}) }];
      })
    : [];
  return { operation, queries, ...(url ? { url } : {}), ...(pattern ? { pattern } : {}), results };
}
