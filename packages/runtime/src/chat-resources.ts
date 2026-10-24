import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import {
  quickSearchTokens,
  rankQuickSearchCandidates,
  scoreQuickSearchCandidate,
} from '@hearth/core';

const run = promisify(execFile);

/** Parses a leading command independently of how the Composer text was entered. */
export function parseLeadingSlashCommand(
  prompt: string,
): { name: string; arguments: string } | undefined {
  const match = /^\/([^\s/]+)(?:\s+([\s\S]*))?$/.exec(prompt.trim());
  return match ? { name: match[1]!, arguments: match[2]?.trim() ?? '' } : undefined;
}

/** Masks matched Markdown code spans without creating new whitespace-delimited Skill tokens. */
function maskInlineCode(text: string): string {
  const runs = [...text.matchAll(/`+/g)];
  let cursor = 0;
  let result = '';
  for (let index = 0; index < runs.length; index++) {
    const opening = runs[index]!;
    let closingIndex = index + 1;
    while (closingIndex < runs.length && runs[closingIndex]![0].length !== opening[0].length)
      closingIndex++;
    if (closingIndex === runs.length) continue;
    const closing = runs[closingIndex]!;
    result += text.slice(cursor, opening.index) + '\0';
    cursor = closing.index + closing[0].length;
    index = closingIndex;
  }
  return result + text.slice(cursor);
}

/** Collects explicit Skill tokens outside Markdown quotes and code, once per invocation. */
export function invokedSkillNames(prompt: string): string[] {
  const names = new Set<string>();
  // Catalog lookup decides ownership; preserve Provider spellings without accepting paths or code delimiters.
  const token = /(^|\s)\/([^\s/`"'<>\0]+)(?=\s|$)/g;
  let fence: string | undefined;
  const prose: string[] = [];
  for (const line of prompt.split(/\r?\n/)) {
    if (line.trimStart().startsWith('>')) {
      prose.push('\0');
      continue;
    }
    const marker = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(line);
    if (fence) {
      if (
        marker &&
        marker[1]![0] === fence[0] &&
        marker[1]!.length >= fence.length &&
        !marker[2]!.trim()
      )
        fence = undefined;
      prose.push('\0');
      continue;
    }
    if (marker) {
      fence = marker[1];
      prose.push('\0');
      continue;
    }
    prose.push(line);
  }
  const text = prose
    .join('\n')
    .split(/\0|\n[ \t]*\n/)
    .map(maskInlineCode)
    .join('\n\0\n');
  for (const match of text.matchAll(token)) names.add(match[2]!);
  return [...names];
}

/** Searches tracked and non-ignored Workspace paths without walking dependency directories. */
export async function searchChatFiles(
  cwd: string,
  query: string,
): Promise<Array<{ path: string; kind: 'file' | 'directory' }>> {
  const { stdout } = await run(
    'git',
    ['-C', cwd, 'ls-files', '-c', '-o', '--exclude-standard', '-z'],
    { timeout: 10_000, maxBuffer: 16 * 1024 * 1024 },
  );
  return rankChatPaths(stdout.split('\0').filter(Boolean), query);
}

/** Derives searchable directories without reading ignored or unrelated directory contents. */
export function rankChatPaths(
  paths: string[],
  query: string,
): Array<{ path: string; kind: 'file' | 'directory' }> {
  const entries = new Map<string, 'file' | 'directory'>();
  for (const path of paths) {
    entries.set(path, 'file');
    const parts = path.split('/');
    for (let index = 1; index < parts.length; index += 1)
      entries.set(parts.slice(0, index).join('/'), 'directory');
  }
  // Preserve alphabetical browsing and use that order to break otherwise equal search scores.
  const candidates = [...entries]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([path, kind]) => ({ path, kind }));
  if (!query.trim()) return candidates.slice(0, 30);
  const tokens = quickSearchTokens(query);
  if (tokens.some((token) => token.includes('/'))) {
    return candidates
      .flatMap((entry) => {
        const candidate = {
          primary: entry.path.slice(entry.path.lastIndexOf('/') + 1),
          secondary: entry.path,
        };
        let score = 0;
        for (const token of tokens) {
          const ordinary = scoreQuickSearchCandidate([token], candidate);
          const pathScore = scorePathPrefixes(entry.path, token);
          if (ordinary === undefined && pathScore === undefined) return [];
          score += Math.max(ordinary ?? 0, pathScore ?? 0);
        }
        return [{ entry, score }];
      })
      .sort(
        (a, b) =>
          b.score - a.score ||
          a.entry.path.length - b.entry.path.length ||
          a.entry.path.localeCompare(b.entry.path),
      )
      .slice(0, 30)
      .map(({ entry }) => entry);
  }
  return rankQuickSearchCandidates(candidates, query, 30, ({ path }) => ({
    primary: path.slice(path.lastIndexOf('/') + 1),
    secondary: path,
  }));
}

/** Rewards ordered directory prefixes above loose subsequences, below exact or full prefixes. */
function scorePathPrefixes(path: string, token: string): number | undefined {
  const prefixes = token.split('/').filter(Boolean);
  if (prefixes.length < 2) return undefined;
  const segments = path.toLowerCase().split('/');
  // Minimize unmatched characters across all alignments; repeated directory names must not
  // force a greedy, distant match. Reverse updates prevent reusing a segment twice.
  const costs = Array<number>(prefixes.length + 1).fill(Infinity);
  costs[0] = 0;
  for (const segment of segments) {
    for (let count = prefixes.length; count > 0; count--) {
      const prefix = prefixes[count - 1]!;
      if (segment.startsWith(prefix))
        costs[count] = Math.min(costs[count]!, costs[count - 1]! + segment.length - prefix.length);
    }
  }
  const unmatched = costs[prefixes.length]!;
  if (!Number.isFinite(unmatched)) return undefined;
  const skipped = segments.length - prefixes.length;
  return 600 + 100 / (1 + skipped * 4 + unmatched);
}
