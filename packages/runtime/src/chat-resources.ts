import { execFile } from 'node:child_process';
import { promisify } from 'node:util';

const run = promisify(execFile);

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
