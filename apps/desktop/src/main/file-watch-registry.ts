import type { WorkspaceId } from '@hearth/contracts';

/** Tracks Renderer watch ownership without exposing Runtime reference counting to callers. */
export class WorkspaceWatchRegistry {
  private readonly owners = new Map<number, Map<WorkspaceId, number>>();
  private readonly totals = new Map<WorkspaceId, number>();

  /** Retains a Workspace and reports whether its Runtime watcher must be started. */
  retain(ownerId: number, workspaceId: WorkspaceId): boolean {
    const owned = this.owners.get(ownerId) ?? new Map<WorkspaceId, number>();
    owned.set(workspaceId, (owned.get(workspaceId) ?? 0) + 1);
    this.owners.set(ownerId, owned);
    const previousTotal = this.totals.get(workspaceId) ?? 0;
    this.totals.set(workspaceId, previousTotal + 1);
    return previousTotal === 0;
  }

  /** Releases a Workspace and reports whether its Runtime watcher must be stopped. */
  release(ownerId: number, workspaceId: WorkspaceId): boolean {
    const owned = this.owners.get(ownerId);
    const ownerCount = owned?.get(workspaceId) ?? 0;
    if (!owned || ownerCount === 0) return false;
    if (ownerCount === 1) owned.delete(workspaceId);
    else owned.set(workspaceId, ownerCount - 1);
    if (owned.size === 0) this.owners.delete(ownerId);

    const total = this.totals.get(workspaceId) ?? 0;
    if (total <= 1) {
      this.totals.delete(workspaceId);
      return true;
    }
    this.totals.set(workspaceId, total - 1);
    return false;
  }

  /** Drops all references owned by one Renderer and returns newly unused Workspaces. */
  releaseOwner(ownerId: number): WorkspaceId[] {
    const owned = this.owners.get(ownerId);
    if (!owned) return [];
    this.owners.delete(ownerId);
    const unused: WorkspaceId[] = [];
    for (const [workspaceId, count] of owned) {
      const remaining = (this.totals.get(workspaceId) ?? 0) - count;
      if (remaining <= 0) {
        this.totals.delete(workspaceId);
        unused.push(workspaceId);
      } else {
        this.totals.set(workspaceId, remaining);
      }
    }
    return unused;
  }

  /** Returns the Workspaces that must be restored after a Runtime restart. */
  activeWorkspaces(): WorkspaceId[] {
    return [...this.totals.keys()];
  }
}
