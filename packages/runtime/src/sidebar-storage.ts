import type { DatabaseSync } from 'node:sqlite';
import {
  SidebarTargetSchema,
  sidebarTargetKey,
  type SidebarState,
  type SidebarTarget,
  type SidebarPinInput,
  type SidebarMoveInput,
} from '@hearth/contracts';

/** Stores local navigation preferences without changing domain list order. Foreign keys own cleanup. */
export class SidebarStorage {
  private readonly db: DatabaseSync;
  constructor(db: DatabaseSync) {
    this.db = db;
  }

  /** Reads Sidebar ordering without changing the domain lists used by other features. */
  read(): SidebarState {
    const projects = this.db
      .prepare(
        `SELECT p.id FROM projects p LEFT JOIN sidebar_project_order s ON s.id = p.id
      ORDER BY s.position IS NULL, s.position, p.created_at, p.rowid`,
      )
      .all() as { id: string }[];
    const workspaces = this.db
      .prepare(
        `SELECT w.id, w.project_id FROM workspaces w LEFT JOIN sidebar_workspace_order s ON s.id = w.id
      ORDER BY s.position IS NULL, s.position, w.is_main_worktree DESC, w.path`,
      )
      .all() as { id: string; project_id: string }[];
    const pins = this.db
      .prepare('SELECT kind, target_id AS id FROM sidebar_pins ORDER BY position, rowid')
      .all();
    return {
      projectOrder: projects.map(
        (row) => SidebarTargetSchema.parse({ kind: 'project', id: row.id }).id,
      ) as SidebarState['projectOrder'],
      workspaceOrders: Object.fromEntries(
        projects.map((project) => [
          project.id,
          workspaces.filter((w) => w.project_id === project.id).map((w) => w.id),
        ]),
      ) as SidebarState['workspaceOrders'],
      pins: pins.map((row) => ({ target: SidebarTargetSchema.parse(row) })),
    };
  }

  private validate(target: SidebarTarget): string | undefined {
    if (target.kind === 'project') {
      if (!this.db.prepare('SELECT 1 FROM projects WHERE id = ?').get(target.id))
        throw new Error('Project no longer exists.');
      return;
    }
    if (target.kind === 'workspace') {
      const row = this.db
        .prepare('SELECT project_id FROM workspaces WHERE id = ?')
        .get(target.id) as { project_id: string } | undefined;
      if (!row) throw new Error('Workspace no longer exists.');
      return row.project_id;
    }
  }

  /** Repeated pin requests preserve position; a new shortcut enters at the front. */
  pin(input: SidebarPinInput): void {
    this.transaction(() => {
      const { target } = input;
      if (!input.pinned) {
        this.db
          .prepare('DELETE FROM sidebar_pins WHERE kind = ? AND target_id = ?')
          .run(target.kind, target.id);
        return;
      }
      this.validate(target);
      this.db
        .prepare(
          `INSERT OR IGNORE INTO sidebar_pins(kind, target_id, project_id, workspace_id, position)
        VALUES (?, ?, ?, ?, (SELECT COALESCE(MIN(position), 0) - 1 FROM sidebar_pins))`,
        )
        .run(
          target.kind,
          target.id,
          target.kind === 'project' ? target.id : null,
          target.kind === 'workspace' ? target.id : null,
        );
    });
  }

  /** Resolves the current sibling list and commits the entire move atomically. */
  move(input: SidebarMoveInput): void {
    this.transaction(() => {
      const parent = this.validate(input.target);
      const state = this.read();
      let siblings: SidebarTarget[];
      if (input.region === 'pins') siblings = state.pins.map((pin) => pin.target);
      else if (input.target.kind === 'project')
        siblings = state.projectOrder.map((id) => ({ kind: 'project', id }));
      else if (input.target.kind === 'workspace')
        siblings = (state.workspaceOrders[parent!] ?? []).map((id) => ({ kind: 'workspace', id }));
      else throw new Error('Unsupported Sidebar target.');
      const key = sidebarTargetKey(input.target);
      if (!siblings.some((target) => sidebarTargetKey(target) === key))
        throw new Error('Source is outside this list.');
      if (
        input.before &&
        !siblings.some((target) => sidebarTargetKey(target) === sidebarTargetKey(input.before!))
      )
        throw new Error('Destination is outside this list.');
      if (input.before && sidebarTargetKey(input.before) === key) return;
      siblings = siblings.filter((target) => sidebarTargetKey(target) !== key);
      const index = input.before
        ? siblings.findIndex(
            (target) => sidebarTargetKey(target) === sidebarTargetKey(input.before!),
          )
        : siblings.length;
      siblings.splice(index, 0, input.target);
      if (input.region === 'pins') {
        const update = this.db.prepare(
          'UPDATE sidebar_pins SET position = ? WHERE kind = ? AND target_id = ?',
        );
        siblings.forEach((target, position) => update.run(position, target.kind, target.id));
      } else {
        const table =
          input.target.kind === 'project' ? 'sidebar_project_order' : 'sidebar_workspace_order';
        const update = this.db.prepare(
          `INSERT INTO ${table}(id, position) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET position = excluded.position`,
        );
        siblings.forEach((target, position) => update.run(target.id, position));
      }
    });
  }

  private transaction(operation: () => void): void {
    this.db.exec('BEGIN IMMEDIATE');
    try {
      operation();
      this.db.exec('COMMIT');
    } catch (error) {
      this.db.exec('ROLLBACK');
      throw error;
    }
  }
}
