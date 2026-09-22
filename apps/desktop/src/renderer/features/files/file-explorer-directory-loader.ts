/** Identifies one directory read within the current loader session. */
interface DirectoryLoadToken {
  revision: number;
  session: number;
}

interface ActiveDirectoryLoad<T> {
  promise: Promise<DirectoryLoadResult<T>>;
  token: DirectoryLoadToken;
}

type DirectoryLoadResult<T> = { status: 'current'; value: T } | { status: 'superseded' };

export interface FileExplorerDirectoryLoadOptions<T> {
  commit: (value: T) => void;
  force?: boolean;
  getCached: () => T | undefined;
  read: () => Promise<T>;
}

/** Coordinates directory reads so only the newest read for each path can update its cache. */
export class FileExplorerDirectoryLoader<T> {
  private readonly activeLoads = new Map<string, ActiveDirectoryLoad<T>>();
  private readonly committedRevisions = new Map<string, number>();
  private readonly currentRevisions = new Map<string, number>();
  private nextRevision = 0;
  private session = 0;

  /** Returns cached data, joins an active read, or starts the requested directory read. */
  async load(
    relativePath: string,
    options: FileExplorerDirectoryLoadOptions<T>,
  ): Promise<T | undefined> {
    if (!options.force) {
      const activeLoad = this.activeLoads.get(relativePath);
      if (activeLoad) return this.awaitLatest(relativePath, activeLoad, options);

      const cached = options.getCached();
      if (cached !== undefined && this.isCommittedRevisionCurrent(relativePath)) return cached;
    }

    return this.awaitLatest(relativePath, this.start(relativePath, options), options);
  }

  /** Returns whether one directory currently has an unresolved read. */
  isLoading(relativePath: string): boolean {
    return this.activeLoads.has(relativePath);
  }

  /** Returns the bounded set of directories with unresolved reads. */
  loadingPaths(): string[] {
    return [...this.activeLoads.keys()];
  }

  /** Invalidates and releases tracking data for a directory and every descendant. */
  invalidateSubtree(relativePath: string): void {
    const descendantPrefix = relativePath ? `${relativePath}/` : '';
    for (const path of this.trackedPaths()) {
      if (relativePath && path !== relativePath && !path.startsWith(descendantPrefix)) continue;
      this.activeLoads.delete(path);
      this.committedRevisions.delete(path);
      this.currentRevisions.delete(path);
    }
  }

  /** Invalidates every outstanding read and releases all retained directory metadata. */
  dispose(): void {
    this.session += 1;
    this.activeLoads.clear();
    this.committedRevisions.clear();
    this.currentRevisions.clear();
  }

  /** Starts a new generation for one directory and commits only while it remains current. */
  private start(
    relativePath: string,
    options: FileExplorerDirectoryLoadOptions<T>,
  ): ActiveDirectoryLoad<T> {
    const token = { revision: this.nextRevision + 1, session: this.session };
    this.nextRevision = token.revision;
    this.currentRevisions.set(relativePath, token.revision);

    const activeLoad = {} as ActiveDirectoryLoad<T>;
    activeLoad.token = token;
    activeLoad.promise = (async (): Promise<DirectoryLoadResult<T>> => {
      const value = await options.read();
      if (!this.isCurrent(relativePath, token)) return { status: 'superseded' };
      options.commit(value);
      this.committedRevisions.set(relativePath, token.revision);
      return { status: 'current', value };
    })().finally(() => {
      if (this.activeLoads.get(relativePath) === activeLoad) this.activeLoads.delete(relativePath);
    });
    this.activeLoads.set(relativePath, activeLoad);
    return activeLoad;
  }

  /** Follows a superseding read without polling or issuing another duplicate request. */
  private async awaitLatest(
    relativePath: string,
    load: ActiveDirectoryLoad<T>,
    options: FileExplorerDirectoryLoadOptions<T>,
  ): Promise<T | undefined> {
    const result = await load.promise;
    if (result.status === 'current') return result.value;

    const latestLoad = this.activeLoads.get(relativePath);
    if (latestLoad && latestLoad !== load)
      return this.awaitLatest(relativePath, latestLoad, options);
    if (!this.isCommittedRevisionCurrent(relativePath)) return undefined;
    return options.getCached();
  }

  /** Returns whether a read still owns the current generation for its directory. */
  private isCurrent(relativePath: string, token: DirectoryLoadToken): boolean {
    return (
      token.session === this.session && this.currentRevisions.get(relativePath) === token.revision
    );
  }

  /** Returns whether the cached value was written by the current directory generation. */
  private isCommittedRevisionCurrent(relativePath: string): boolean {
    const currentRevision = this.currentRevisions.get(relativePath);
    return (
      currentRevision !== undefined && this.committedRevisions.get(relativePath) === currentRevision
    );
  }

  /** Builds the bounded set of paths currently retained by the loader. */
  private trackedPaths(): Set<string> {
    return new Set([
      ...this.activeLoads.keys(),
      ...this.committedRevisions.keys(),
      ...this.currentRevisions.keys(),
    ]);
  }
}
