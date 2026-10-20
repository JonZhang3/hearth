import { cn } from '@hearth/ui/lib/utils';
import { useRef } from 'react';
import type { TerminalLayoutNode, TerminalTab, WorkspaceId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { TerminalTabView } from './terminal-tab-view';

/** All panes stay mounted; only the selected pane may claim keyboard focus. */
export function TerminalTabSurface({
  workspaceId,
  tab,
  active,
  onDefaultTitleResolved,
  onTitleChange,
  onParkReadyChange,
}: {
  workspaceId: WorkspaceId;
  tab: TerminalTab;
  active: boolean;
  onDefaultTitleResolved: (tabId: string, title: string) => void;
  onTitleChange: (tabId: string, title: string) => Promise<void>;
  onParkReadyChange: (ready: boolean) => void;
}) {
  const ready = useRef(new Map<string, boolean>());
  const panes = useRef(tab.panes);
  panes.current = tab.panes;
  const render = (node: TerminalLayoutNode): React.ReactNode =>
    node.kind === 'leaf' ? (
      <div
        key={node.paneId}
        className="relative flex min-h-0 min-w-0 flex-1"
        onFocusCapture={() => {
          if (node.paneId !== tab.activePaneId)
            void useAppStore.getState().selectTerminalPane(workspaceId, tab.id, node.paneId);
        }}
      >
        <TerminalTabView
          workspaceId={workspaceId}
          tab={{ ...tab, activePaneId: node.paneId }}
          active={active}
          shortcutActive={active && node.paneId === tab.activePaneId}
          onDefaultTitleResolved={onDefaultTitleResolved}
          onTitleChange={onTitleChange}
          onParkReadyChange={(value) => {
            ready.current.set(node.paneId, value);
            onParkReadyChange(panes.current.every((pane) => ready.current.get(pane.id) === true));
          }}
        />
      </div>
    ) : (
      <div
        className={cn(
          'flex min-h-0 min-w-0 flex-1',
          node.direction === 'horizontal' ? 'flex-row' : 'flex-col',
        )}
      >
        <div className="flex min-h-0 min-w-0" style={{ flex: node.ratio }}>
          {render(node.first)}
        </div>
        <div className="flex min-h-0 min-w-0" style={{ flex: 1 - node.ratio }}>
          {render(node.second)}
        </div>
      </div>
    );
  return render(tab.layout);
}
