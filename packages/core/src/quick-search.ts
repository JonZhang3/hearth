export interface QuickSearchCandidate {
  primary: string;
  secondary?: string;
}

interface RankedQuickSearchCandidate<T> {
  item: T;
  index: number;
  score: number;
  primaryLength: number;
}

/** Normalizes a quick-search query into case-insensitive tokens shared by every result source. */
export function quickSearchTokens(query: string): string[] {
  return query.trim().toLowerCase().split(/\s+/).filter(Boolean);
}

/** Scores one candidate while favoring exact names and path-segment prefixes over loose matches. */
export function scoreQuickSearchCandidate(
  tokens: readonly string[],
  candidate: QuickSearchCandidate,
): number | undefined {
  if (tokens.length === 0) return 0;
  const primary = candidate.primary.toLowerCase();
  const secondary = candidate.secondary?.toLowerCase() ?? '';
  let total = 0;
  for (const token of tokens) {
    const primaryScore = scoreField(primary, token, true);
    const secondaryScore = scoreField(secondary, token, false);
    const score = Math.max(primaryScore, secondaryScore);
    if (score < 0) return undefined;
    total += score;
  }
  return total;
}

/** Returns a stable, bounded ranking without sorting or retaining candidates that cannot enter the result. */
export function rankQuickSearchCandidates<T>(
  items: readonly T[],
  query: string,
  limit: number,
  candidateFor: (item: T) => QuickSearchCandidate,
): T[] {
  if (limit <= 0) return [];
  const tokens = quickSearchTokens(query);
  const ranked: RankedQuickSearchCandidate<T>[] = [];
  for (let index = 0; index < items.length; index += 1) {
    const item = items[index]!;
    const candidate = candidateFor(item);
    const score = scoreQuickSearchCandidate(tokens, candidate);
    if (score === undefined) continue;
    const entry = { item, index, score, primaryLength: candidate.primary.length };
    const insertion = ranked.findIndex((current) => compareRanked(entry, current) < 0);
    if (insertion < 0) ranked.push(entry);
    else ranked.splice(insertion, 0, entry);
    if (ranked.length > limit) ranked.pop();
  }
  return ranked.map(({ item }) => item);
}

function scoreField(value: string, token: string, primary: boolean): number {
  if (!value) return -1;
  const weight = primary ? 100 : 0;
  if (value === token) return 1_000 + weight;
  if (value.startsWith(token)) return 800 + weight;
  if (hasSegmentPrefix(value, token)) return 650 + weight;
  const substringIndex = value.indexOf(token);
  if (substringIndex >= 0) return 450 + weight - Math.min(substringIndex, 100);
  return isSubsequence(value, token) ? 200 + weight : -1;
}

function hasSegmentPrefix(value: string, token: string): boolean {
  let index = value.indexOf(token);
  while (index >= 0) {
    if (
      index === 0 ||
      value[index - 1] === '/' ||
      value[index - 1] === '\\' ||
      value[index - 1] === '-' ||
      value[index - 1] === '_'
    )
      return true;
    index = value.indexOf(token, index + 1);
  }
  return false;
}

function isSubsequence(value: string, token: string): boolean {
  let tokenIndex = 0;
  for (let index = 0; index < value.length && tokenIndex < token.length; index += 1) {
    if (value[index] === token[tokenIndex]) tokenIndex += 1;
  }
  return tokenIndex === token.length;
}

function compareRanked<T>(
  left: RankedQuickSearchCandidate<T>,
  right: RankedQuickSearchCandidate<T>,
): number {
  if (left.score !== right.score) return right.score - left.score;
  if (left.primaryLength !== right.primaryLength) return left.primaryLength - right.primaryLength;
  return left.index - right.index;
}
