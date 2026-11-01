/** Parses the supported GitHub query subset without allowing repository scope escape. */
export function buildGitHubQuery(
  query: string,
  kind: 'issue' | 'pr',
  repositories: readonly string[],
  login: string,
): string {
  const tokens = query.match(/(?:[^\s"]|"[^"]*")+/g) ?? [];
  if ((query.match(/"/g)?.length ?? 0) % 2 || /[()]/.test(query))
    throw new Error('GITHUB_INVALID_QUERY');
  const allowed = new Set([
    'is',
    'state',
    'assignee',
    'author',
    'label',
    'review-requested',
    'repo',
  ]);
  const scope = new Set(repositories.map((value) => value.toLowerCase()));
  const selected = new Set<string>();
  const states = new Set<string>();
  const normalized: string[] = [];
  for (const token of tokens) {
    if (/^(AND|OR|NOT)$/i.test(token) || token.startsWith('-'))
      throw new Error('GITHUB_INVALID_QUERY');
    const separator = token.indexOf(':');
    if (separator < 0) {
      normalized.push(token);
      continue;
    }
    const key = token.slice(0, separator).toLowerCase();
    let value = token.slice(separator + 1);
    if (!allowed.has(key) || !value) throw new Error('GITHUB_INVALID_QUERY');
    if (key === 'repo') {
      value = value.replace(/^"|"$/g, '').toLowerCase();
      if (!scope.has(value)) throw new Error('GITHUB_QUERY_OUTSIDE_PROJECT');
      selected.add(value);
      continue;
    }
    if (key === 'is' && ['issue', 'pr'].includes(value)) {
      if (value !== kind) throw new Error('GITHUB_INVALID_QUERY');
      continue;
    }
    if (key === 'state' && !['open', 'closed'].includes(value))
      throw new Error('GITHUB_INVALID_QUERY');
    if (key === 'is' || key === 'state') {
      if (
        !['open', 'closed', 'merged', 'unmerged', 'draft'].includes(value) ||
        (kind === 'issue' && !['open', 'closed'].includes(value))
      )
        throw new Error('GITHUB_INVALID_QUERY');
      if (['open', 'closed', 'merged'].includes(value)) states.add(value);
    }
    if (key === 'review-requested' && kind !== 'pr') throw new Error('GITHUB_INVALID_QUERY');
    if (value === '@me') value = login;
    normalized.push(`${key}:${value}`);
  }
  if (states.size > 1 || scope.size === 0) throw new Error('GITHUB_INVALID_QUERY');
  return [
    `is:${kind}`,
    ...[...(selected.size ? selected : scope)].map((repo) => `repo:${repo}`),
    ...normalized,
  ].join(' ');
}

/** Extracts github.com repository identities from Git fetch/push URLs. */
export function gitHubRepositoryFromRemote(value: string): string | undefined {
  let path: string;
  if (/^git@github\.com:/i.test(value)) path = value.slice(value.indexOf(':') + 1);
  else {
    try {
      const url = new URL(value);
      if (
        !['https:', 'ssh:'].includes(url.protocol) ||
        url.hostname.toLowerCase() !== 'github.com' ||
        url.search ||
        url.hash
      )
        return undefined;
      path = url.pathname.slice(1);
    } catch {
      return undefined;
    }
  }
  path = path.replace(/\/$/, '').replace(/\.git$/i, '');
  return /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(path) &&
    path.split('/').every((part) => part !== '.' && part !== '..')
    ? path
    : undefined;
}

/** Changes one visual filter while preserving the rest of the user's query. */
export function setGitHubQueryFilter(query: string, key: string, value: string): string {
  const tokens = query.match(/(?:[^\s"]|"[^"]*")+/g) ?? [];
  const states = new Set(['open', 'closed', 'merged', 'unmerged', 'draft']);
  const kept = tokens.filter((token) => {
    if (key === 'state')
      return !['state', 'is'].some(
        (prefix) => token.startsWith(`${prefix}:`) && states.has(token.slice(prefix.length + 1)),
      );
    return !token.startsWith(`${key}:`);
  });
  if (value)
    kept.push(`${key === 'state' ? 'is' : key}:${value.includes(' ') ? `"${value}"` : value}`);
  return kept.join(' ');
}
export function getGitHubQueryFilter(query: string, key: string): string {
  const tokens = query.match(/(?:[^\s"]|"[^"]*")+/g) ?? [];
  if (key === 'state')
    return (
      tokens
        .find((token) => /^(is|state):(open|closed|merged|unmerged|draft)$/.test(token))
        ?.split(':')[1] ?? ''
    );
  return (
    tokens
      .find((token) => token.startsWith(`${key}:`))
      ?.slice(key.length + 1)
      .replace(/^"|"$/g, '') ?? ''
  );
}
