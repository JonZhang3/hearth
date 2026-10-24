import type { WorkspaceId, WorkspaceTab } from '@hearth/contracts';

export interface SwitcherTab {
  workspaceId: WorkspaceId;
  projectName: string;
  workspaceName: string;
  tab: WorkspaceTab;
}

export const switcherTabKey = (entry: Pick<SwitcherTab, 'workspaceId' | 'tab'>) =>
  `${entry.workspaceId}\0${entry.tab.id}`;

/** Keeps unvisited tabs in their source order while moving actual visits to the front. */
export function orderSwitcherTabs(
  entries: SwitcherTab[],
  recent: readonly string[],
): SwitcherTab[] {
  const remaining = new Map(entries.map((entry) => [switcherTabKey(entry), entry]));
  const ordered: SwitcherTab[] = [];
  for (const key of recent) {
    const entry = remaining.get(key);
    if (entry) {
      ordered.push(entry);
      remaining.delete(key);
    }
  }
  return [...ordered, ...remaining.values()];
}

export function cycleSwitcherIndex(index: number, direction: number, count: number): number {
  return count ? (index + direction + count) % count : 0;
}

/** Prunes a frozen candidate list without reordering it as background metadata arrives. */
export function pruneSwitcherTabs(
  entries: SwitcherTab[],
  selected: number,
  live: SwitcherTab[],
): { entries: SwitcherTab[]; selected: number } {
  const byKey = new Map(live.map((entry) => [switcherTabKey(entry), entry]));
  const key = entries[selected] && switcherTabKey(entries[selected]!);
  const next = entries.flatMap((entry) => {
    const current = byKey.get(switcherTabKey(entry));
    return current ? [current] : [];
  });
  const retained = next.findIndex((entry) => switcherTabKey(entry) === key);
  return {
    entries: next,
    selected: retained >= 0 ? retained : Math.min(selected, Math.max(0, next.length - 1)),
  };
}
