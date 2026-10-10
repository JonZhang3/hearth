import { dirname, isAbsolute } from 'node:path';
import type { WorkspaceId } from '@hearth/contracts';
import { isDescendantOrEqual, type TerminalLinkTargetMetadata } from './terminal-link-access';

/** Reuses native directory authorization while retaining file identity across the dialog. */
export class ExternalFileAccessController {
  private readonly grants = new Map<string, Set<string>>();
  private queue = Promise.resolve();
  private generation = 0;

  constructor(
    private readonly inspect: (path: string) => Promise<TerminalLinkTargetMetadata>,
    private readonly confirm: (path: string, directory: string) => Promise<boolean>,
  ) {}

  async authorize(ownerId: string, workspaceId: WorkspaceId, path: string): Promise<string | null> {
    if (!isAbsolute(path) || path.includes('\0'))
      throw new Error('External path must be absolute.');
    const generation = this.generation;
    const initial = await this.inspect(path);
    if (initial.kind !== 'file') throw new Error('External reference is not a file.');
    const key = `${ownerId}\0${workspaceId}`;
    const authorized = () =>
      [...(this.grants.get(key) ?? [])].some((root) =>
        isDescendantOrEqual(initial.absolutePath, root),
      );
    // Publish the grant before another queued request checks the same directory.
    const authorization = this.queue.then(async () => {
      if (generation !== this.generation) throw new Error('External file authorization expired.');
      if (
        !authorized() &&
        !(await this.confirm(initial.absolutePath, dirname(initial.absolutePath)))
      )
        return null;
      const current = await this.inspect(path);
      if (
        generation !== this.generation ||
        current.kind !== 'file' ||
        current.absolutePath !== initial.absolutePath ||
        current.device !== initial.device ||
        current.inode !== initial.inode ||
        current.mode !== initial.mode
      )
        throw new Error('External file changed while awaiting authorization.');
      const roots = this.grants.get(key) ?? new Set<string>();
      roots.add(dirname(current.absolutePath));
      this.grants.set(key, roots);
      return current.absolutePath;
    });
    this.queue = authorization.then(
      () => undefined,
      () => undefined,
    );
    return authorization;
  }

  revokeOwner(ownerId: string): void {
    this.generation++;
    for (const key of this.grants.keys())
      if (key.startsWith(`${ownerId}\0`)) this.grants.delete(key);
  }

  clear(): void {
    this.generation++;
    this.grants.clear();
  }
}
