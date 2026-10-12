import { stat } from 'node:fs/promises';
import { isAbsolute, win32 } from 'node:path';
import type { ExternalPathMetadata } from '@hearth/contracts';

/** Inspects explicit native paths without reading contents or issuing access grants. */
export async function inspectExternalPaths(
  paths: readonly string[],
): Promise<ExternalPathMetadata[]> {
  if (
    paths.length > 100 ||
    paths.some((path) => (!isAbsolute(path) && !win32.isAbsolute(path)) || path.includes('\0'))
  )
    throw new Error('External paths must be bounded absolute paths.');
  return Promise.all(
    paths.map(async (path) => {
      // Chat accepts Windows paths on POSIX hosts; foreign paths must not invalidate native siblings.
      if (!isAbsolute(path)) return { path, pathKind: null };
      try {
        const metadata = await stat(path);
        return {
          path,
          pathKind: metadata.isDirectory() ? 'directory' : metadata.isFile() ? 'file' : null,
        };
      } catch {
        // An unavailable reference must not hide valid siblings or interrupt Chat rendering.
        return { path, pathKind: null };
      }
    }),
  );
}
