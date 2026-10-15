import { applyPatch, diffLines, parsePatch, reversePatch } from 'diff';
import type { StoredTurnDiff } from './turn-diff-store.ts';

/** jsdiff strips quotes but leaves Git's byte-oriented C escapes intact. */
export function decodeGitPatchPath(path: string): string {
  const escapes: Record<string, string> = {
    a: '\x07',
    b: '\b',
    t: '\t',
    n: '\n',
    v: '\v',
    f: '\f',
    r: '\r',
    '"': '"',
    '\\': '\\',
  };
  return path.replace(/(?:\\[0-7]{3})+|\\([abtnvfr"\\])/g, (match, escaped: string | undefined) =>
    escaped
      ? escapes[escaped]!
      : Buffer.from(match.match(/[0-7]{3}/g)!.map((octal: string) => parseInt(octal, 8))).toString(
          'utf8',
        ),
  );
}

/** Reverses only an exact, unambiguous replacement. Missing evidence is never an empty file. */
export function reverseReplacement(
  current: string,
  before: string,
  after: string,
): string | undefined {
  if (!after || current.indexOf(after) < 0 || current.indexOf(after) !== current.lastIndexOf(after))
    return;
  return current.replace(after, () => before);
}

/** Batched edits address one original file; never reverse them as a sequential edit chain. */
export function reverseToolEdits(
  current: string,
  input: Record<string, unknown> | undefined,
): string | undefined {
  if (!input) return;
  const values = Array.isArray(input.edits) ? input.edits : [input];
  const pairs: Array<{ before: string; after: string }> = [];
  for (const value of values) {
    if (!value || typeof value !== 'object') return;
    const edit = value as Record<string, unknown>;
    const before = edit.old_string ?? edit.oldString ?? edit.oldText;
    const after = edit.new_string ?? edit.newString ?? edit.newText;
    if (typeof before !== 'string' || typeof after !== 'string') return;
    pairs.push({ before, after });
  }
  if (!pairs.length) return;
  const replace = (source: string, reverse: boolean): string | undefined => {
    const ranges = [];
    for (const pair of pairs) {
      const needle = reverse ? pair.after : pair.before;
      const start = source.indexOf(needle);
      if (!needle || start < 0 || start !== source.lastIndexOf(needle)) return;
      ranges.push({ start, end: start + needle.length, text: reverse ? pair.before : pair.after });
    }
    ranges.sort((a, b) => b.start - a.start);
    let result = source;
    let boundary = source.length;
    for (const range of ranges) {
      if (range.end > boundary) return;
      result = result.slice(0, range.start) + range.text + result.slice(range.end);
      boundary = range.start;
    }
    return result;
  };
  const original = replace(current, true);
  return original !== undefined && replace(original, false) === current ? original : undefined;
}

/** Keeps the first pre-image and last post-image only while the evidence chain is continuous. */
export function mergeTurnEvidence(
  previous: StoredTurnDiff | null,
  next: StoredTurnDiff,
): StoredTurnDiff {
  if (!previous) return withStats(next);
  if (JSON.stringify(previous) === JSON.stringify(withStats(next))) return previous;
  if (previous.state === 'text' && next.state === 'text' && previous.modified === next.original)
    return withStats({ ...next, original: previous.original });
  // Repeated terminal updates often repeat the same final contents.
  if (previous.state === 'text' && next.state === 'text' && previous.modified === next.modified)
    return previous;
  return { path: next.path, state: 'missing' };
}

export function withStats(file: StoredTurnDiff): StoredTurnDiff {
  if (file.state !== 'text') return file;
  let additions = 0,
    deletions = 0;
  for (const part of diffLines(file.original ?? '', file.modified ?? '')) {
    if (part.added) additions += part.count;
    if (part.removed) deletions += part.count;
  }
  return { ...file, additions, deletions };
}

/** A tool patch may establish a pre-image only when it applies exactly in reverse. */
export function reverseFilePatch(current: string, patch: string): string | undefined {
  try {
    const files = parsePatch(patch);
    if (files.length !== 1) return;
    const result = applyPatch(current, reversePatch(files[0]!), { fuzzFactor: 0 });
    if (result === false || applyPatch(result, files[0]!, { fuzzFactor: 0 }) !== current) return;
    return result;
  } catch {
    return;
  }
}

/** Splits a provider-owned net patch without borrowing present-day workspace contents. */
export function splitTurnPatch(patch: string): StoredTurnDiff[] | undefined {
  if (!patch.trim()) return [];
  const result: StoredTurnDiff[] = [];
  // Git metadata-only files have no unified headers. Isolate each section so
  // one unsupported or malformed file cannot erase other complete evidence.
  for (const section of patch.split(/(?=^diff --git )/m).filter((value) => value.trim())) {
    const heading =
      /^diff --git ("a\/(?:[^"\\]|\\.)*"|a\/.+?) ("b\/(?:[^"\\]|\\.)*"|b\/.+?)\r?$/m.exec(section);
    const headingName = /^deleted file mode /m.test(section) ? heading?.[1] : heading?.[2];
    const fallbackPath = headingName
      ? decodeGitPatchPath(headingName.replace(/^"|"$/g, '')).replace(/^[ab]\//, '')
      : undefined;
    const binary = /^(?:GIT binary patch|Binary files |Submodule )/m.test(section);
    let parsed: ReturnType<typeof parsePatch> = [];
    try {
      parsed = parsePatch(section);
    } catch {
      /* Preserve the file identity below. */
    }
    let found = false;
    for (const file of parsed) {
      if (!file.oldFileName || !file.newFileName) continue;
      const rawPath = file.newFileName === '/dev/null' ? file.oldFileName : file.newFileName;
      if (!rawPath) continue;
      const path = decodeGitPatchPath(rawPath).replace(/^[ab]\//, '');
      found = true;
      if (binary) {
        result.push({ path, state: 'missing' });
        continue;
      }
      const additions = file.hunks.reduce(
        (sum, hunk) => sum + hunk.lines.filter((line) => line.startsWith('+')).length,
        0,
      );
      const deletions = file.hunks.reduce(
        (sum, hunk) => sum + hunk.lines.filter((line) => line.startsWith('-')).length,
        0,
      );
      const text =
        parsed.length === 1
          ? section
          : `--- ${file.oldFileName}\n+++ ${file.newFileName}\n` +
            file.hunks
              .map(
                (h) =>
                  `@@ -${h.oldStart},${h.oldLines} +${h.newStart},${h.newLines} @@\n${h.lines.join('\n')}\n`,
              )
              .join('');
      result.push({ path, state: 'patch', patch: text, additions, deletions });
    }
    if (!found && fallbackPath) {
      const metadataOnly =
        !binary &&
        !/^(?:@@|--- |\+\+\+ )/m.test(section) &&
        /^(?:(?:new|deleted) file mode|old mode|new mode|rename from|rename to|copy from|copy to) /m.test(
          section,
        );
      result.push(
        metadataOnly
          ? { path: fallbackPath, state: 'patch', patch: section, additions: 0, deletions: 0 }
          : { path: fallbackPath, state: 'missing' },
      );
    }
  }
  return result.length ? result : undefined;
}
