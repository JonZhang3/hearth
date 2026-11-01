import { HeaderToolbarContext } from '../shell/header-toolbar';
import { useCallback, useContext } from 'react';
import { create } from 'zustand';
import type { WorkspaceId } from '@hearth/contracts';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';

interface HeaderTarget {
  workspaceId: WorkspaceId;
  tabId: string;
  element: HTMLDivElement;
  toolbar: React.ContextType<typeof HeaderToolbarContext>;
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
  const toolbar = useContext(HeaderToolbarContext);
  const attach = useCallback(
    (element: HTMLDivElement | null) => {
      if (!element) return;
      useHeaderTargets.setState(({ targets }) => ({
        targets: [...targets, { workspaceId, tabId, element, toolbar }],
      }));
      return () =>
        useHeaderTargets.setState(({ targets }) => ({
          targets: targets.filter((target) => target.element !== element),
        }));
    },
    [workspaceId, tabId, toolbar],
  );
  return <div ref={attach} data-chat-details-header={tabId} className="window-no-drag contents" />;
}

/** Matches the presentation document so detached tabs never render controls in Main. */
export function useChatDetailsHeader(workspaceId: WorkspaceId, tabId: string) {
  const host = useHostEnvironment();
  return useHeaderTargets((state) =>
    state.targets.find(
      (target) =>
        target.workspaceId === workspaceId &&
        target.tabId === tabId &&
        target.element.ownerDocument === host.document,
    ),
  );
}
