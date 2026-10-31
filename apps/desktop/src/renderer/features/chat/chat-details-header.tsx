import { useCallback } from 'react';
import { create } from 'zustand';
import type { WorkspaceId } from '@hearth/contracts';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';

interface HeaderTarget {
  workspaceId: WorkspaceId;
  tabId: string;
  element: HTMLDivElement;
}

const useHeaderTargets = create<{ targets: HeaderTarget[] }>(() => ({ targets: [] }));

/** Provides a tab-owned portal destination without moving the retained conversation. */
export function ChatDetailsHeaderSlot({
  workspaceId,
  tabId,
}: {
  workspaceId: WorkspaceId;
  tabId: string;
}) {
  const attach = useCallback(
    (element: HTMLDivElement | null) => {
      if (!element) return;
      useHeaderTargets.setState(({ targets }) => ({
        targets: [...targets, { workspaceId, tabId, element }],
      }));
      return () =>
        useHeaderTargets.setState(({ targets }) => ({
          targets: targets.filter((target) => target.element !== element),
        }));
    },
    [workspaceId, tabId],
  );
  return (
    <div
      ref={attach}
      data-chat-details-header={tabId}
      className="window-no-drag flex shrink-0 items-center"
    />
  );
}

/** Matches the presentation document so detached tabs never render controls in Main. */
export function useChatDetailsHeader(workspaceId: WorkspaceId, tabId: string) {
  const host = useHostEnvironment();
  return useHeaderTargets(
    (state) =>
      state.targets.find(
        (target) =>
          target.workspaceId === workspaceId &&
          target.tabId === tabId &&
          target.element.ownerDocument === host.document,
      )?.element,
  );
}
