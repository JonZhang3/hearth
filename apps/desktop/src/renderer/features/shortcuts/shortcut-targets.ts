import type { WorkspaceSession } from '@hearth/contracts';

/** DOM ownership wins over the last activated tab when focus moves between split headers. */
export function shortcutTabTarget(
  session: WorkspaceSession | undefined,
  tabId?: string,
  groupId?: string,
) {
  const groupTab = session?.tabGroups.find((group) => group.id === groupId)?.activeTabId;
  return session?.tabs.find((tab) => tab.id === (tabId ?? groupTab ?? session.activeTabId));
}
interface GroupBounds {
  id: string;
  left: number;
  right: number;
  top: number;
  bottom: number;
}
/** Only groups sharing a perpendicular edge range are directional neighbors. */
export function adjacentShortcutGroup(
  groups: readonly GroupBounds[],
  currentId: string,
  direction: string,
): string | undefined {
  const origin = groups.find((group) => group.id === currentId);
  if (!origin) return undefined;
  const x = (origin.left + origin.right) / 2,
    y = (origin.top + origin.bottom) / 2;
  return groups
    .filter((group) => group.id !== currentId)
    .map((group) => {
      const dx = (group.left + group.right) / 2 - x,
        dy = (group.top + group.bottom) / 2 - y;
      const horizontalOverlap = group.right > origin.left + 1 && group.left < origin.right - 1;
      const verticalOverlap = group.bottom > origin.top + 1 && group.top < origin.bottom - 1;
      const valid =
        direction === 'left'
          ? dx < -1 && verticalOverlap
          : direction === 'right'
            ? dx > 1 && verticalOverlap
            : direction === 'up'
              ? dy < -1 && horizontalOverlap
              : direction === 'down'
                ? dy > 1 && horizontalOverlap
                : false;
      return {
        id: group.id,
        valid,
        score:
          direction === 'left' || direction === 'right'
            ? Math.abs(dx) + Math.abs(dy) * 2
            : Math.abs(dy) + Math.abs(dx) * 2,
      };
    })
    .filter((group) => group.valid)
    .sort((a, b) => a.score - b.score)[0]?.id;
}
