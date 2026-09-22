import { lstat, realpath } from 'node:fs/promises';
import { basename, dirname, isAbsolute, relative, resolve, sep } from 'node:path';

/** Resolves a relative path lexically and rejects any Workspace escape. */
export function resolveContainedPath(rootPath: string, relativePath: string): string {
  if (
    isAbsolute(relativePath) ||
    relativePath.includes('\0') ||
    relativePath.split(/[\\/]/).includes('..')
  ) {
    throw new Error('Path escapes the Workspace.');
  }
  const candidate = resolve(rootPath, relativePath || '.');
  assertContainedPath(rootPath, candidate);
  return candidate;
}

/** Rejects absolute paths outside the canonical Workspace root. */
export function assertContainedPath(rootPath: string, candidate: string): void {
  const candidateRelative = relative(rootPath, candidate);
  if (
    candidateRelative.startsWith(`..${sep}`) ||
    candidateRelative === '..' ||
    isAbsolute(candidateRelative)
  ) {
    throw new Error('Path escapes the Workspace.');
  }
}

/** Resolves an existing entry without following its final symbolic link outside the Workspace. */
export async function resolveContainedEntryPath(
  rootPath: string,
  relativePath: string,
): Promise<string> {
  const lexicalCandidate = resolveContainedPath(rootPath, relativePath);
  const candidate = resolve(await realpath(dirname(lexicalCandidate)), basename(lexicalCandidate));
  assertContainedPath(rootPath, candidate);
  const metadata = await lstat(candidate);
  if (!metadata.isSymbolicLink()) assertContainedPath(rootPath, await realpath(candidate));
  return candidate;
}
