import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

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
  const needle = query.trim().toLowerCase();
  const terms = needle.split(/\s+/).filter(Boolean);
  const rank = (path: string) => {
    const name = path.split('/').at(-1)!.toLowerCase();
    return name === needle ? 0 : name.startsWith(needle) ? 1 : name.includes(needle) ? 2 : 3;
  };
  return [...entries]
    .filter(([path]) => terms.every((term) => path.toLowerCase().includes(term)))
    .sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b))
    .slice(0, 30)
    .map(([path, kind]) => ({ path, kind }));
}
