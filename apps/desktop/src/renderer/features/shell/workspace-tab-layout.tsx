import { HeaderToolbar } from './header-toolbar';
import { ChatDetailsHeaderSlot } from '../chat/chat-details-header';
import { DetachedTabPlaceholder, DetachedTabIcon } from '../detached-tabs/detached-tab-placeholder';
import { openDetachedTab } from '../detached-tabs/detached-tab-state';
import { toast } from '@hearth/ui/components/toast';
import { ShortcutKbd } from '../shortcuts/shortcut-kbd';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Cancel01Icon,
  LayoutTwoColumnIcon,
  PinIcon,
  SidebarRightIcon,
  SquareArrowLeft01Icon,
} from '@hugeicons/core-free-icons';
import {
  SplitPaneBottomIcon,
  SplitPaneLeftIcon,
  SplitPaneRightIcon,
  SplitPaneTopIcon,
  WindowDetachIcon,
} from '../../components/app-icons';
import type {
  WorkspaceSession,
  WorkspaceTab,
  WorkspaceTabGroup,
  WorkspaceTabGroupId,
  WorkspaceTabGroupLayoutNode,
  WorkspaceSidebarTool,
} from '@hearth/contracts';
import { WorkspaceTabGroupIdSchema } from '@hearth/contracts';
import {
  MAX_WORKSPACE_TAB_GROUPS,
  canPlaceWorkspaceTabInSidebar,
  type WorkspaceTabMoveTarget,
} from '@hearth/core';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuPortal,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import {
  MorphingTabs,
  type MorphingTabsExternalInsertionRect,
  type MorphingTabsItem,
  type MorphingTabDragEvent,
} from '@hearth/ui/components/motion/morphing-tabs';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import {
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import {
  resolveWorkspaceDropPreviewRect,
  resolveWorkspaceTabInsertionFromTabTarget,
  resolveWorkspaceTabDropZone,
  workspaceDropRectContains,
  type WorkspaceDropPoint,
  type WorkspaceDropRect,
  type WorkspaceTabInsertionItem,
  type WorkspaceTabDropZone,
} from './workspace-tab-drop-preview';
import { WORKSPACE_SURFACE_LAYERS } from './workspace-tab-surfaces';
import {
  createWorkspaceTabExternalInsertionStore,
  type WorkspaceTabExternalInsertionStore,
} from './workspace-tab-external-insertion';

type SplitDirection = 'left' | 'right' | 'up' | 'down';

type DragData = {
  kind: 'workspace-tab';
  sessionId: string;
  tabId: string;
  source: 'group' | 'sidebar';
  groupId?: WorkspaceTabGroupId;
};

interface WorkspaceGroupDropGeometry {
  groupId: WorkspaceTabGroupId;
  panelRect: WorkspaceDropRect;
  bodyRect: WorkspaceDropRect;
  tabSequence: WorkspaceTabSequenceGeometry | null;
}

interface WorkspaceTabSequenceGeometry {
  areaControlRects: readonly WorkspaceDropRect[];
  railRect: WorkspaceDropRect;
  tabs: readonly WorkspaceTabInsertionItem[];
}

/** Routes geometry-sensitive Chat views through the Shell-level retained surface plane. */
export function workspaceTabRetainsMountedContent(tab: WorkspaceTab): boolean {
  return tab.kind === 'chat' && tab.status === 'ready';
}

interface WorkspaceSidebarDropGeometry {
  panelRect: WorkspaceDropRect;
  tabSequence: WorkspaceTabSequenceGeometry | null;
}

interface WorkspaceDropGeometrySnapshot {
  groups: readonly WorkspaceGroupDropGeometry[];
  sidebar: WorkspaceSidebarDropGeometry | null;
}

type WorkspaceDropPreview =
  | {
      kind: 'group';
      groupId: WorkspaceTabGroupId;
      zone: WorkspaceTabDropZone;
      rect: WorkspaceDropRect;
    }
  | { kind: 'sidebar'; zone: 'center'; rect: WorkspaceDropRect }
  | {
      kind: 'tab-insertion';
      destination: 'group' | 'sidebar';
      groupId?: WorkspaceTabGroupId;
      index: number;
      anchorTabId: string | null;
      side: 'left' | 'right';
      rect: WorkspaceDropRect;
    };

interface SidebarToolItem {
  id: WorkspaceSidebarTool;
  label: string;
  title?: string;
  icon: ReactNode;
  content: ReactNode;
  disabled?: boolean;
}

interface WorkspaceTabLayoutProps {
  externalInsertionStore?: WorkspaceTabExternalInsertionStore;
  onExternalInsertionRectChange?: (
    targetKey: string,
    rect: MorphingTabsExternalInsertionRect | null,
  ) => void;
  onTabDrag?: (event: MorphingTabDragEvent) => boolean;
  onReorderSidebarTabs: (ids: string[]) => void;
  session: WorkspaceSession;
  mainMinWidth: number;
  mainAriaLabel: string;
  sidebarAriaLabel: string;
  sidebarTools: readonly SidebarToolItem[];
  sidebarVisible: boolean;
  sidebarWidth: number;
  sidebarResizeHandle?: ReactNode;
  startContent?: ReactNode;
  endContent?: ReactNode;
  emptyContent: ReactNode;
  createControl: (groupId: WorkspaceTabGroupId) => ReactNode;
  renderTabContent: (tab: WorkspaceTab) => ReactNode;
  renderTabIcon: (tab: WorkspaceTab) => ReactNode;
  getTabTitle: (tab: WorkspaceTab) => string;
  onActivateTab: (tabId: string) => void;
  onPinTab: (tabId: string) => void;
  onActivateTool: (tool: WorkspaceSidebarTool) => void;
  onCloseTool: (tool: WorkspaceSidebarTool) => void;
  onCloseTab: (tabId: string) => void;
  onMoveTab: (tabId: string, target: WorkspaceTabMoveTarget) => void;
  onReorderTabs: (groupId: WorkspaceTabGroupId, orderedIds: string[], movedTabId: string) => void;
  onResizeSplit: (path: readonly ('first' | 'second')[], ratio: number) => void;
}

const sidebarInsertionTargetKey = 'sidebar';

/** Returns a stable subscription key for one main-area Tab Group. */
function groupInsertionTargetKey(groupId: WorkspaceTabGroupId): string {
  return `group:${groupId}`;
}

/** Subscribes only the Tab header addressed by one external insertion target. */
function useWorkspaceTabExternalInsertion(
  store: WorkspaceTabExternalInsertionStore | undefined,
  key: string,
) {
  return useSyncExternalStore(
    useCallback((listener) => store?.subscribe(key, listener) ?? (() => undefined), [key, store]),
    useCallback(() => store?.getSnapshot(key) ?? null, [key, store]),
    () => null,
  );
}

/** Copies a DOM rectangle into stable viewport-relative geometry. */
function workspaceDropRect(element: Element): WorkspaceDropRect {
  const rect = element.getBoundingClientRect();
  return { left: rect.left, top: rect.top, width: rect.width, height: rect.height };
}

/** Captures stable Tab insertion geometry and fixed Sidebar tool targets. */
function captureWorkspaceTabSequence(container: Element): WorkspaceTabSequenceGeometry | null {
  const rail = container.querySelector<HTMLElement>('[role="tablist"]');
  if (!rail) return null;
  const railRect = workspaceDropRect(rail);
  const tabs = Array.from(container.querySelectorAll<HTMLElement>('[data-workspace-tab-id]'))
    .flatMap((element) => {
      const tabId = element.dataset.workspaceTabId;
      const index = Number.parseInt(element.dataset.workspaceTabIndex ?? '', 10);
      return tabId && Number.isInteger(index)
        ? [{ tabId, index, rect: workspaceDropRect(element) }]
        : [];
    })
    .sort((left, right) => left.index - right.index);
  // Add and close controls move when an insertion slot opens. Their old bounds
  // must not cut holes in the destination rail during a captured Tab gesture.
  const areaControlRects = Array.from(rail.querySelectorAll<HTMLElement>('[role="tab"]'))
    .filter((element) => !element.closest('[data-workspace-tab-id]'))
    .map(workspaceDropRect);
  return {
    areaControlRects,
    railRect,
    tabs,
  };
}

/** Captures all drop geometry once so pointer movement performs no layout reads. */
function captureWorkspaceDropGeometry(root: HTMLElement | null): WorkspaceDropGeometrySnapshot {
  if (!root) return { groups: [], sidebar: null };
  const groups: WorkspaceGroupDropGeometry[] = [];
  for (const panel of root.querySelectorAll<HTMLElement>('[data-workspace-tab-group]')) {
    const parsedGroupId = WorkspaceTabGroupIdSchema.safeParse(panel.dataset.workspaceTabGroup);
    const body = panel.querySelector<HTMLElement>('[data-workspace-tab-group-body]');
    if (!parsedGroupId.success || !body) continue;
    groups.push({
      groupId: parsedGroupId.data,
      panelRect: workspaceDropRect(panel),
      bodyRect: workspaceDropRect(body),
      tabSequence: captureWorkspaceTabSequence(panel),
    });
  }
  const sidebar = root.querySelector<HTMLElement>('[data-workspace-tab-sidebar]');
  const sidebarRect = sidebar ? workspaceDropRect(sidebar) : null;
  return {
    groups,
    sidebar:
      sidebar && sidebarRect && sidebarRect.width > 0 && sidebarRect.height > 0
        ? { panelRect: sidebarRect, tabSequence: captureWorkspaceTabSequence(sidebar) }
        : null,
  };
}

/** Avoids React updates while the pointer remains inside the same preview zone. */
function workspaceDropPreviewEqual(
  left: WorkspaceDropPreview | null,
  right: WorkspaceDropPreview | null,
): boolean {
  if (left === right) return true;
  if (!left || !right || left.kind !== right.kind) return false;
  if (
    left.kind === 'group' &&
    right.kind === 'group' &&
    (left.groupId !== right.groupId || left.zone !== right.zone)
  )
    return false;
  if (left.kind === 'sidebar' && right.kind === 'sidebar' && left.zone !== right.zone) return false;
  if (left.kind === 'tab-insertion' && right.kind === 'tab-insertion') {
    if (
      left.destination !== right.destination ||
      left.groupId !== right.groupId ||
      left.index !== right.index ||
      left.anchorTabId !== right.anchorTabId ||
      left.side !== right.side
    )
      return false;
  }
  return (
    left.rect.left === right.rect.left &&
    left.rect.top === right.rect.top &&
    left.rect.width === right.rect.width &&
    left.rect.height === right.rect.height
  );
}

/** Creates the canonical insertion boundary for an otherwise empty Tab rail. */
function emptyWorkspaceTabInsertionRect(railRect: WorkspaceDropRect): WorkspaceDropRect {
  return {
    left: railRect.left,
    top: railRect.top + 4,
    width: 2,
    height: Math.max(0, railRect.height - 8),
  };
}

/** Returns the nesting depth of a Group leaf or null when the layout is inconsistent. */
function workspaceGroupDepth(
  node: WorkspaceTabGroupLayoutNode,
  groupId: WorkspaceTabGroupId,
  depth = 0,
): number | null {
  if (node.kind === 'leaf') return node.groupId === groupId ? depth : null;
  return (
    workspaceGroupDepth(node.first, groupId, depth + 1) ??
    workspaceGroupDepth(node.second, groupId, depth + 1)
  );
}

/** Checks both persisted limits before presenting an edge split target. */
function canSplitWorkspaceGroup(session: WorkspaceSession, groupId: WorkspaceTabGroupId): boolean {
  return (
    session.tabGroups.length < MAX_WORKSPACE_TAB_GROUPS &&
    (workspaceGroupDepth(session.mainLayout, groupId) ?? 2) < 2
  );
}

/** Adds cross-region dragging and move actions around one Morphing Tabs item. */
function DraggableTabFrame({
  tab,
  source,
  workspaceId,
  groupId,
  index,
  onMove,
  onClose,
  onPin,
  preview,
  canSplit,
  children,
}: {
  tab: WorkspaceTab;
  source: 'group' | 'sidebar';
  workspaceId: WorkspaceSession['workspaceId'];
  groupId?: WorkspaceTabGroupId;
  index: number;
  onMove: (target: WorkspaceTabMoveTarget) => void;
  onClose: () => void;
  onPin: () => void;
  preview: boolean;
  canSplit: boolean;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  // A separator is meaningful only when at least one move action precedes Close.
  const canMoveToSidebar = source === 'group' && canPlaceWorkspaceTabInSidebar(tab);
  const hasMoveActions = source === 'sidebar' || canSplit || canMoveToSidebar;
  const moveToSplit = (direction: SplitDirection): void => {
    const targetGroupId = source === 'group' ? groupId : undefined;
    if (!targetGroupId) return;
    onMove({
      kind: 'split',
      groupId: targetGroupId,
      direction,
      groupIdHint: WorkspaceTabGroupIdSchema.parse(crypto.randomUUID()),
    });
  };

  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>
        <div data-workspace-tab-id={tab.id} data-workspace-tab-index={index} className="relative">
          {children}
        </div>
      </ContextMenuTrigger>
      <ContextMenuContent>
        {tab.kind === 'terminal' || (tab.kind === 'chat' && tab.status === 'ready') ? (
          <ContextMenuItem
            onSelect={() =>
              void openDetachedTab({ workspaceId, tabId: tab.id }).catch((error) =>
                toast.error(String(error)),
              )
            }
          >
            <HugeiconsIcon icon={WindowDetachIcon} />
            {t('detached.open')}
          </ContextMenuItem>
        ) : null}
        {preview ? (
          <ContextMenuGroup>
            <ContextMenuItem onSelect={onPin}>
              <HugeiconsIcon icon={PinIcon} />
              {t('workspace.pinTab')}
              <ShortcutKbd className="ml-auto" commandId="tab.pin" />
            </ContextMenuItem>
          </ContextMenuGroup>
        ) : null}
        {preview && hasMoveActions ? <ContextMenuSeparator /> : null}
        {hasMoveActions ? (
          <ContextMenuGroup>
            {source === 'group' ? (
              <>
                {canSplit ? (
                  <ContextMenuSub>
                    <ContextMenuSubTrigger>
                      <HugeiconsIcon icon={LayoutTwoColumnIcon} />
                      {t('workspace.moveToSplit')}
                    </ContextMenuSubTrigger>
                    <ContextMenuPortal>
                      <ContextMenuSubContent>
                        <ContextMenuGroup>
                          <ContextMenuItem onSelect={() => moveToSplit('left')}>
                            <HugeiconsIcon icon={SplitPaneLeftIcon} />
                            {t('workspace.splitLeft')}
                          </ContextMenuItem>
                          <ContextMenuItem onSelect={() => moveToSplit('right')}>
                            <HugeiconsIcon icon={SplitPaneRightIcon} />
                            {t('workspace.splitRight')}
                          </ContextMenuItem>
                          <ContextMenuItem onSelect={() => moveToSplit('up')}>
                            <HugeiconsIcon icon={SplitPaneTopIcon} />
                            {t('workspace.splitUp')}
                          </ContextMenuItem>
                          <ContextMenuItem onSelect={() => moveToSplit('down')}>
                            <HugeiconsIcon icon={SplitPaneBottomIcon} />
                            {t('workspace.splitDown')}
                          </ContextMenuItem>
                        </ContextMenuGroup>
                      </ContextMenuSubContent>
                    </ContextMenuPortal>
                  </ContextMenuSub>
                ) : null}
                {canMoveToSidebar ? (
                  <ContextMenuItem onSelect={() => onMove({ kind: 'sidebar' })}>
                    <HugeiconsIcon icon={SidebarRightIcon} />
                    {t('workspace.moveToSidebar')}
                  </ContextMenuItem>
                ) : null}
              </>
            ) : (
              <ContextMenuItem onSelect={() => onMove({ kind: 'group', groupId: groupId! })}>
                <HugeiconsIcon icon={SquareArrowLeft01Icon} />
                {t('workspace.moveToMain')}
              </ContextMenuItem>
            )}
          </ContextMenuGroup>
        ) : null}
        {hasMoveActions ? <ContextMenuSeparator /> : null}
        <ContextMenuGroup>
          <ContextMenuItem onSelect={onClose}>
            <HugeiconsIcon icon={Cancel01Icon} />
            {t('workspace.closeTab')}
            <ShortcutKbd className="ml-auto" commandId="tab.close" />
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}

/** Provides pointer and keyboard resizing for one persisted split node. */
function SplitResizeHandle({
  direction,
  ratio,
  onCommit,
}: {
  direction: 'horizontal' | 'vertical';
  ratio: number;
  onCommit: (ratio: number) => void;
}) {
  const vertical = direction === 'horizontal';
  const resizeCleanupRef = useRef<(() => void) | null>(null);

  // Unmounting a split must release capture without persisting a stale ratio.
  useEffect(() => () => resizeCleanupRef.current?.(), []);

  /** Keeps the active highlight local to the captured resize gesture. */
  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>): void => {
    if (event.button !== 0 || resizeCleanupRef.current) return;
    const handle = event.currentTarget;
    const container = handle.parentElement;
    const first = handle.previousElementSibling as HTMLElement | null;
    const second = handle.nextElementSibling as HTMLElement | null;
    if (!container || !first || !second) return;
    const rect = container.getBoundingClientRect();
    let nextRatio = ratio;
    const pointerId = event.pointerId;
    handle.setPointerCapture(event.pointerId);
    handle.dataset.resizing = '';
    const update = (pointerEvent: PointerEvent): void => {
      if (pointerEvent.pointerId !== pointerId) return;
      const raw = vertical
        ? (pointerEvent.clientX - rect.left) / rect.width
        : (pointerEvent.clientY - rect.top) / rect.height;
      nextRatio = Math.min(0.85, Math.max(0.15, raw));
      first.style.flex = `${nextRatio} 1 0%`;
      second.style.flex = `${1 - nextRatio} 1 0%`;
    };
    /** Removes listeners before releasing capture to prevent duplicate commits. */
    const cleanup = (): void => {
      handle.removeEventListener('pointermove', update);
      handle.removeEventListener('pointerup', finish);
      handle.removeEventListener('pointercancel', finish);
      handle.removeEventListener('lostpointercapture', finish);
      delete handle.dataset.resizing;
      resizeCleanupRef.current = null;
      if (handle.hasPointerCapture(pointerId)) handle.releasePointerCapture(pointerId);
    };
    const finish = (pointerEvent: PointerEvent): void => {
      if (pointerEvent.pointerId !== pointerId) return;
      cleanup();
      onCommit(nextRatio);
    };
    resizeCleanupRef.current = cleanup;
    handle.addEventListener('pointermove', update);
    handle.addEventListener('pointerup', finish);
    handle.addEventListener('pointercancel', finish);
    handle.addEventListener('lostpointercapture', finish);
    event.preventDefault();
  };
  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>): void => {
    const delta =
      event.key === 'ArrowLeft' || event.key === 'ArrowUp'
        ? -0.05
        : event.key === 'ArrowRight' || event.key === 'ArrowDown'
          ? 0.05
          : 0;
    if (!delta) return;
    event.preventDefault();
    onCommit(Math.min(0.85, Math.max(0.15, ratio + delta)));
  };
  return (
    <div
      role="separator"
      tabIndex={0}
      aria-orientation={vertical ? 'vertical' : 'horizontal'}
      aria-valuemin={15}
      aria-valuemax={85}
      aria-valuenow={Math.round(ratio * 100)}
      className={cn(
        'workspace-split-resize-handle window-no-drag relative shrink-0 outline-none before:absolute before:bg-edge',
        vertical
          ? 'w-1 cursor-col-resize before:inset-y-0 before:left-1/2 before:w-px'
          : 'h-1 cursor-row-resize before:inset-x-0 before:top-1/2 before:h-px',
      )}
      style={{ zIndex: WORKSPACE_SURFACE_LAYERS.resizeHandle }}
      onPointerDown={handlePointerDown}
      onKeyDown={handleKeyDown}
    />
  );
}

/** Renders one main-area Group with a local active Tab and body drop zones. */
function TabGroupPanel({
  group,
  tabs,
  firstGroupId,
  lastGroupId,
  props,
}: {
  group: WorkspaceTabGroup;
  tabs: WorkspaceTab[];
  firstGroupId: WorkspaceTabGroupId;
  lastGroupId: WorkspaceTabGroupId;
  props: WorkspaceTabLayoutProps;
}) {
  const insertionTargetKey = groupInsertionTargetKey(group.id);
  const externalInsertion = useWorkspaceTabExternalInsertion(
    props.externalInsertionStore,
    insertionTargetKey,
  );
  const handleExternalInsertionRectChange = useCallback(
    (rect: MorphingTabsExternalInsertionRect | null) =>
      props.onExternalInsertionRectChange?.(insertionTargetKey, rect),
    [insertionTargetKey, props.onExternalInsertionRectChange],
  );
  const activeTab = tabs.find((tab) => tab.id === group.activeTabId) ?? tabs[0];
  const canSplit = tabs.length > 1 && canSplitWorkspaceGroup(props.session, group.id);
  // Reuse content elements when only the transient header insertion changes.
  const items = useMemo<MorphingTabsItem[]>(
    () =>
      tabs.map((tab) => ({
        id: tab.id,
        label: props.getTabTitle(tab),
        icon: (
          <DetachedTabIcon workspaceId={props.session.workspaceId} tabId={tab.id}>
            {props.renderTabIcon(tab)}
          </DetachedTabIcon>
        ),
        content: (
          <DetachedTabPlaceholder workspaceId={props.session.workspaceId} tabId={tab.id}>
            {workspaceTabRetainsMountedContent(tab) ? null : props.renderTabContent(tab)}
          </DetachedTabPlaceholder>
        ),
        contentTransition:
          tab.kind === 'terminal' || tab.kind === 'browser' ? 'lightweight' : 'standard',
        labelClassName: group.previewTabId === tab.id ? 'italic [font-synthesis:style]' : undefined,
      })),
    [group.previewTabId, props.getTabTitle, props.renderTabContent, props.renderTabIcon, tabs],
  );
  return (
    <section
      className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background"
      data-workspace-tab-group={group.id}
    >
      <MorphingTabs
        ariaLabel={props.mainAriaLabel}
        className="window-drag-region h-full"
        classNames={{
          rail: 'select-none',
          tab: 'window-no-drag',
          close: 'window-no-drag',
          content: 'window-no-drag',
        }}
        items={items}
        value={activeTab?.id ?? null}
        onOrderChange={(ids, movedId) => props.onReorderTabs(group.id, ids, movedId)}
        onTabDoubleClick={(tabId) => {
          if (group.previewTabId === tabId) props.onPinTab(tabId);
        }}
        onTabDrag={props.onTabDrag}
        externalInsertion={externalInsertion}
        onExternalInsertionRectChange={handleExternalInsertionRectChange}
        startContent={group.id === firstGroupId ? props.startContent : null}
        tabEndContent={props.createControl(group.id)}
        endContent={
          <HeaderToolbar>
            {activeTab?.kind === 'chat' && activeTab.status === 'ready' ? (
              <ChatDetailsHeaderSlot workspaceId={props.session.workspaceId} tabId={activeTab.id} />
            ) : null}
            {group.id === lastGroupId ? props.endContent : null}
          </HeaderToolbar>
        }
        emptyContent={props.emptyContent}
        panelProps={{
          'data-workspace-tab-group-body': group.id,
          'data-workspace-tab-anchor': activeTab?.id,
        }}
        renderTab={(item, renderedTab) => {
          const index = tabs.findIndex((tab) => tab.id === item.id);
          const tab = tabs[index];
          return tab ? (
            <DraggableTabFrame
              tab={tab}
              workspaceId={props.session.workspaceId}
              source="group"
              groupId={group.id}
              index={index}
              onMove={(target) => props.onMoveTab(tab.id, target)}
              onClose={() => props.onCloseTab(tab.id)}
              onPin={() => props.onPinTab(tab.id)}
              preview={group.previewTabId === tab.id}
              canSplit={canSplit}
            >
              {renderedTab}
            </DraggableTabFrame>
          ) : (
            renderedTab
          );
        }}
        onValueChange={(tabId) => {
          if (tabId) props.onActivateTab(tabId);
        }}
        onClose={props.onCloseTab}
      />
    </section>
  );
}

/** Composes the bounded split tree and routes every leaf to its Group panel. */
function SplitLayout({
  node,
  path,
  groupsById,
  tabsById,
  firstGroupId,
  lastGroupId,
  props,
}: {
  node: WorkspaceTabGroupLayoutNode;
  path: readonly ('first' | 'second')[];
  groupsById: ReadonlyMap<string, WorkspaceTabGroup>;
  tabsById: ReadonlyMap<string, WorkspaceTab>;
  firstGroupId: WorkspaceTabGroupId;
  lastGroupId: WorkspaceTabGroupId;
  props: WorkspaceTabLayoutProps;
}): ReactNode {
  if (node.kind === 'leaf') {
    const group = groupsById.get(node.groupId);
    if (!group) return null;
    return (
      <TabGroupPanel
        group={group}
        tabs={group.tabIds.flatMap((id) => tabsById.get(id) ?? [])}
        firstGroupId={firstGroupId}
        lastGroupId={lastGroupId}
        props={props}
      />
    );
  }
  return (
    <div
      className={cn(
        'flex min-h-0 min-w-0 flex-1 overflow-hidden',
        node.direction === 'vertical' && 'flex-col',
      )}
    >
      <div className="flex min-h-0 min-w-0 overflow-hidden" style={{ flex: `${node.ratio} 1 0%` }}>
        <SplitLayout
          node={node.first}
          path={[...path, 'first']}
          groupsById={groupsById}
          tabsById={tabsById}
          firstGroupId={firstGroupId}
          lastGroupId={lastGroupId}
          props={props}
        />
      </div>
      <SplitResizeHandle
        direction={node.direction}
        ratio={node.ratio}
        onCommit={(ratio) => props.onResizeSplit(path, ratio)}
      />
      <div
        className="flex min-h-0 min-w-0 overflow-hidden"
        style={{ flex: `${1 - node.ratio} 1 0%` }}
      >
        <SplitLayout
          node={node.second}
          path={[...path, 'second']}
          groupsById={groupsById}
          tabsById={tabsById}
          firstGroupId={firstGroupId}
          lastGroupId={lastGroupId}
          props={props}
        />
      </div>
    </div>
  );
}

/** Renders the mixed fixed-tool and movable-content Sidebar strip. */
function WorkspaceTabSidebarComponent({ props }: { props: WorkspaceTabLayoutProps }) {
  const externalInsertion = useWorkspaceTabExternalInsertion(
    props.externalInsertionStore,
    sidebarInsertionTargetKey,
  );
  const handleExternalInsertionRectChange = useCallback(
    (rect: MorphingTabsExternalInsertionRect | null) =>
      props.onExternalInsertionRectChange?.(sidebarInsertionTargetKey, rect),
    [props.onExternalInsertionRectChange],
  );
  const tabsById = useMemo(
    () => new Map(props.session.tabs.map((tab) => [tab.id, tab])),
    [props.session.tabs],
  );
  const contentTabs = useMemo(
    () => props.session.sidebar.tabIds.flatMap((id) => tabsById.get(id) ?? []),
    [props.session.sidebar.tabIds, tabsById],
  );
  const activeContent = contentTabs.find((tab) => tab.id === props.session.sidebar.activeTabId);
  const activeTool =
    props.sidebarTools.find((tool) => tool.id === props.session.sidebar.activeTool) ??
    props.sidebarTools[0];
  const items = useMemo<MorphingTabsItem[]>(
    () =>
      [
        ...props.sidebarTools.map((tool) => ({
          id: tool.id,
          label: tool.label,
          icon: tool.icon,
          content: null,
          disabled: tool.disabled,
          closable: true,
          reorderable: true,
          tabClassName: 'window-no-drag',
        })),
        ...contentTabs.map((tab) => ({
          id: tab.id,
          label: props.getTabTitle(tab),
          icon: (
            <DetachedTabIcon workspaceId={props.session.workspaceId} tabId={tab.id}>
              {props.renderTabIcon(tab)}
            </DetachedTabIcon>
          ),
          content: null,
          contentTransition:
            tab.kind === 'terminal' || tab.kind === 'browser'
              ? ('lightweight' as const)
              : ('standard' as const),
        })),
      ].sort(
        (a, b) =>
          props.session.sidebar.itemOrder.indexOf(a.id) -
          props.session.sidebar.itemOrder.indexOf(b.id),
      ),
    [
      contentTabs,
      props.getTabTitle,
      props.renderTabIcon,
      props.sidebarTools,
      props.session.sidebar.itemOrder,
    ],
  );
  const panelOverlay = useMemo(
    () => (
      <>
        {props.sidebarTools.map((tool) => {
          const active = !activeContent && activeTool?.id === tool.id;
          return (
            <div
              key={tool.id}
              className={cn(
                'absolute inset-0 z-10 flex min-h-0 min-w-0 w-full [&>div]:w-full',
                !active && 'invisible pointer-events-none',
              )}
              aria-hidden={!active}
              inert={!active}
            >
              {tool.content}
            </div>
          );
        })}
        {contentTabs
          .filter(
            (tab) =>
              !workspaceTabRetainsMountedContent(tab) ||
              tab.kind === 'chat' ||
              tab.kind === 'terminal',
          )
          .map((tab) => (
            <div
              key={tab.id}
              className={cn(
                'absolute inset-0 z-10 flex min-h-0 min-w-0',
                workspaceTabRetainsMountedContent(tab) && 'pointer-events-none',
                tab.id !== activeContent?.id && 'invisible pointer-events-none',
              )}
              aria-hidden={tab.id !== activeContent?.id}
              inert={tab.id !== activeContent?.id}
            >
              <DetachedTabPlaceholder workspaceId={props.session.workspaceId} tabId={tab.id}>
                {workspaceTabRetainsMountedContent(tab) ? null : props.renderTabContent(tab)}
              </DetachedTabPlaceholder>
            </div>
          ))}
      </>
    ),
    [activeContent?.id, activeTool?.id, contentTabs, props.renderTabContent, props.sidebarTools],
  );
  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      <MorphingTabs
        ariaLabel={props.sidebarAriaLabel}
        className="h-full w-full min-w-60 self-stretch"
        classNames={{
          root: 'w-full',
          tab: 'window-no-drag',
          close: 'window-no-drag',
          content: 'window-no-drag w-full [&>div]:w-full',
        }}
        items={items}
        value={activeContent?.id ?? activeTool?.id ?? null}
        onOrderChange={(ids) => props.onReorderSidebarTabs(ids)}
        onTabDrag={props.onTabDrag}
        externalInsertion={externalInsertion}
        onExternalInsertionRectChange={handleExternalInsertionRectChange}
        panelProps={{ 'data-workspace-tab-anchor': activeContent?.id }}
        panelOverlay={panelOverlay}
        renderTab={(item, renderedTab) => {
          const tool = props.sidebarTools.find((candidate) => candidate.id === item.id);
          if (tool) {
            return (
              <Tooltip>
                <TooltipTrigger asChild>{renderedTab}</TooltipTrigger>
                <TooltipContent side="bottom" sideOffset={2}>
                  {tool.title ?? tool.label}
                </TooltipContent>
              </Tooltip>
            );
          }
          const index = contentTabs.findIndex((tab) => tab.id === item.id);
          const tab = contentTabs[index];
          return tab ? (
            <DraggableTabFrame
              tab={tab}
              workspaceId={props.session.workspaceId}
              source="sidebar"
              groupId={props.session.focusedGroupId}
              index={index}
              onMove={(target) => props.onMoveTab(tab.id, target)}
              onClose={() => props.onCloseTab(tab.id)}
              onPin={() => props.onPinTab(tab.id)}
              preview={false}
              canSplit={false}
            >
              {renderedTab}
            </DraggableTabFrame>
          ) : (
            renderedTab
          );
        }}
        onValueChange={(id) => {
          if (!id) return;
          const tool = props.sidebarTools.find((candidate) => candidate.id === id);
          if (tool) props.onActivateTool(tool.id);
          else props.onActivateTab(id);
        }}
        onClose={(id) => {
          const tool = props.sidebarTools.find((tool) => tool.id === id);
          if (tool) props.onCloseTool(tool.id);
          else if (tabsById.has(id)) props.onCloseTab(id);
        }}
      />
    </div>
  );
}

/** Prevents Sidebar preference writes from rebuilding the tool strip and its active content. */
const WorkspaceTabSidebar = memo(WorkspaceTabSidebarComponent, (previous, next) => {
  const previousSidebar = previous.props.session.sidebar;
  const nextSidebar = next.props.session.sidebar;
  return (
    previous.props.session.tabs === next.props.session.tabs &&
    previous.props.session.focusedGroupId === next.props.session.focusedGroupId &&
    previousSidebar.activeTabId === nextSidebar.activeTabId &&
    previousSidebar.activeTool === nextSidebar.activeTool &&
    previousSidebar.openTools === nextSidebar.openTools &&
    previousSidebar.itemOrder === nextSidebar.itemOrder &&
    previousSidebar.tabIds === nextSidebar.tabIds &&
    previous.props.sidebarAriaLabel === next.props.sidebarAriaLabel &&
    previous.props.sidebarTools === next.props.sidebarTools &&
    previous.props.getTabTitle === next.props.getTabTitle &&
    previous.props.onActivateTab === next.props.onActivateTab &&
    previous.props.onPinTab === next.props.onPinTab &&
    previous.props.onActivateTool === next.props.onActivateTool &&
    previous.props.onCloseTool === next.props.onCloseTool &&
    previous.props.onCloseTab === next.props.onCloseTab &&
    previous.props.externalInsertionStore === next.props.externalInsertionStore &&
    previous.props.onExternalInsertionRectChange === next.props.onExternalInsertionRectChange &&
    previous.props.onTabDrag === next.props.onTabDrag &&
    previous.props.onReorderTabs === next.props.onReorderTabs &&
    previous.props.onReorderSidebarTabs === next.props.onReorderSidebarTabs &&
    previous.props.onMoveTab === next.props.onMoveTab &&
    previous.props.renderTabContent === next.props.renderTabContent &&
    previous.props.renderTabIcon === next.props.renderTabIcon
  );
});

interface WorkspaceMainAreaProps {
  firstGroupId: WorkspaceTabGroupId;
  groupsById: ReadonlyMap<string, WorkspaceTabGroup>;
  lastGroupId: WorkspaceTabGroupId;
  props: WorkspaceTabLayoutProps;
  tabsById: ReadonlyMap<string, WorkspaceTab>;
}

/** Keeps Sidebar-only session changes outside the main split layout render path. */
const WorkspaceMainArea = memo(
  function WorkspaceMainArea({
    firstGroupId,
    groupsById,
    lastGroupId,
    props,
    tabsById,
  }: WorkspaceMainAreaProps) {
    return (
      <main className="flex min-h-0 min-w-0 flex-1" style={{ minWidth: props.mainMinWidth }}>
        <SplitLayout
          node={props.session.mainLayout}
          path={[]}
          groupsById={groupsById}
          tabsById={tabsById}
          firstGroupId={firstGroupId}
          lastGroupId={lastGroupId}
          props={props}
        />
      </main>
    );
  },
  (previous, next) =>
    previous.groupsById === next.groupsById &&
    previous.tabsById === next.tabsById &&
    previous.props.session.mainLayout === next.props.session.mainLayout &&
    previous.props.session.tabGroups === next.props.session.tabGroups &&
    previous.firstGroupId === next.firstGroupId &&
    previous.lastGroupId === next.lastGroupId &&
    previous.props.mainMinWidth === next.props.mainMinWidth &&
    previous.props.mainAriaLabel === next.props.mainAriaLabel &&
    previous.props.startContent === next.props.startContent &&
    previous.props.endContent === next.props.endContent &&
    previous.props.emptyContent === next.props.emptyContent &&
    previous.props.createControl === next.props.createControl &&
    previous.props.getTabTitle === next.props.getTabTitle &&
    previous.props.onActivateTab === next.props.onActivateTab &&
    previous.props.onPinTab === next.props.onPinTab &&
    previous.props.onCloseTab === next.props.onCloseTab &&
    previous.props.externalInsertionStore === next.props.externalInsertionStore &&
    previous.props.onExternalInsertionRectChange === next.props.onExternalInsertionRectChange &&
    previous.props.onTabDrag === next.props.onTabDrag &&
    previous.props.onReorderTabs === next.props.onReorderTabs &&
    previous.props.onReorderSidebarTabs === next.props.onReorderSidebarTabs &&
    previous.props.onMoveTab === next.props.onMoveTab &&
    previous.props.onResizeSplit === next.props.onResizeSplit &&
    previous.props.renderTabContent === next.props.renderTabContent &&
    previous.props.renderTabIcon === next.props.renderTabIcon,
);

/** Renders the active drop target above retained surfaces without updating the Workspace layout tree. */
function WorkspaceGlobalDropOverlay({ preview }: { preview: WorkspaceDropPreview | null }) {
  if (!preview || typeof document === 'undefined') return null;
  const previewName =
    preview.kind === 'group'
      ? preview.zone
      : preview.kind === 'sidebar'
        ? 'sidebar'
        : 'tab-insertion';
  return createPortal(
    <div
      aria-hidden
      className="pointer-events-none fixed"
      data-workspace-drop-preview={previewName}
      style={{
        left: preview.rect.left,
        top: preview.rect.top,
        width: preview.rect.width,
        height: preview.rect.height,
        zIndex: WORKSPACE_SURFACE_LAYERS.dropPreview,
      }}
    >
      {preview.kind === 'tab-insertion' ? (
        <div className="absolute inset-0 rounded-full bg-primary shadow-raised" />
      ) : (
        <div className="absolute inset-2 rounded-lg border-2 border-primary/50 bg-primary/10 shadow-raised" />
      )}
    </div>,
    document.body,
  );
}

/** Owns cross-Group drag routing while keeping layout state in the Workspace Store. */
function WorkspaceTabLayoutComponent(props: WorkspaceTabLayoutProps) {
  const [externalInsertionStore] = useState(createWorkspaceTabExternalInsertionStore);
  const sourceDragRef = useRef<DragData | null>(null);
  const lastDragEventRef = useRef<MorphingTabDragEvent | null>(null);
  const externalSlotRef = useRef<{ key: string; rect: MorphingTabsExternalInsertionRect } | null>(
    null,
  );
  const pendingInsertionClearRef = useRef<number | null>(null);
  const floatingRef = useRef<HTMLDivElement>(null);
  const floatingPositionRef = useRef({ x: 0, y: 0, width: 0, height: 0 });
  const layoutRootRef = useRef<HTMLDivElement>(null);
  const dragGeometryRef = useRef<WorkspaceDropGeometrySnapshot | null>(null);
  const [activeTab, setActiveTab] = useState<WorkspaceTab | null>(null);
  const [dropPreview, setDropPreview] = useState<WorkspaceDropPreview | null>(null);
  const tabsById = useMemo(
    () => new Map(props.session.tabs.map((tab) => [tab.id, tab])),
    [props.session.tabs],
  );
  const groupsById = useMemo(
    () => new Map(props.session.tabGroups.map((group) => [group.id, group])),
    [props.session.tabGroups],
  );
  const leafIds = useMemo(() => {
    const visit = (node: WorkspaceTabGroupLayoutNode): WorkspaceTabGroupId[] =>
      node.kind === 'leaf' ? [node.groupId] : [...visit(node.first), ...visit(node.second)];
    return visit(props.session.mainLayout);
  }, [props.session.mainLayout]);
  /** Positions the global preview without publishing high-frequency pointer state to React. */
  const updateFloatingPreview = useCallback(
    (event: MorphingTabDragEvent, slot?: MorphingTabsExternalInsertionRect | null): void => {
      const width = slot?.width ?? event.sourceRect.width;
      const height = slot?.height ?? event.sourceRect.height;
      const grabRatioX = event.sourceRect.width > 0 ? event.offsetX / event.sourceRect.width : 0.5;
      const grabRatioY =
        event.sourceRect.height > 0 ? event.offsetY / event.sourceRect.height : 0.5;
      const position = {
        x: event.x - width * Math.max(0, Math.min(1, grabRatioX)),
        y: event.y - height * Math.max(0, Math.min(1, grabRatioY)),
        width,
        height,
      };
      floatingPositionRef.current = position;
      if (!floatingRef.current) return;
      floatingRef.current.style.width = `${width}px`;
      floatingRef.current.style.height = `${height}px`;
      floatingRef.current.style.transform = `translate3d(${position.x}px,${position.y}px,0)`;
    },
    [],
  );

  const clearDrag = useCallback((): void => {
    if (pendingInsertionClearRef.current !== null) {
      cancelAnimationFrame(pendingInsertionClearRef.current);
      pendingInsertionClearRef.current = null;
    }
    externalInsertionStore.clear(sourceDragRef.current?.sessionId);
    setActiveTab(null);
    setDropPreview(null);
    externalSlotRef.current = null;
    lastDragEventRef.current = null;
    dragGeometryRef.current = null;
    sourceDragRef.current = null;
  }, [externalInsertionStore]);

  useEffect(
    () => () => {
      if (pendingInsertionClearRef.current !== null)
        cancelAnimationFrame(pendingInsertionClearRef.current);
      externalInsertionStore.clear();
    },
    [externalInsertionStore],
  );

  /** Adapts the floating preview after the destination rail measures its reserved slot. */
  const handleExternalInsertionRectChange = useCallback(
    (targetKey: string, rect: MorphingTabsExternalInsertionRect | null): void => {
      if (externalInsertionStore.getTargetKey() !== targetKey) return;
      externalSlotRef.current = rect ? { key: targetKey, rect } : null;
      const event = lastDragEventRef.current;
      if (event) updateFloatingPreview(event, rect);
    },
    [externalInsertionStore, updateFloatingPreview],
  );

  /** Resolves both the visible feedback and final drop from the same geometry snapshot. */
  const resolveDropPreview = useCallback(
    (event: MorphingTabDragEvent): WorkspaceDropPreview | null => {
      const drag = sourceDragRef.current;
      const geometry = dragGeometryRef.current;
      const point = { x: event.x, y: event.y };

      const draggedTab = tabsById.get(drag?.tabId ?? '');
      if (!drag || drag.kind !== 'workspace-tab' || !geometry || !point || !draggedTab) return null;

      const pointHitsSidebarTool = geometry.sidebar?.tabSequence?.areaControlRects.some((rect) =>
        workspaceDropRectContains(rect, point),
      );
      if (pointHitsSidebarTool) {
        if (drag.source === 'sidebar') return null;
        return geometry.sidebar && canPlaceWorkspaceTabInSidebar(draggedTab)
          ? { kind: 'sidebar', zone: 'center', rect: geometry.sidebar.panelRect }
          : null;
      }

      // Cross-region Header insertion uses the pointer inside the destination rail.
      const headerTarget = geometry.groups.find(
        (group) =>
          group.tabSequence && workspaceDropRectContains(group.tabSequence.railRect, point),
      );
      if (headerTarget) {
        const sequence = headerTarget.tabSequence;
        const hovered =
          sequence?.tabs.find((tab) => point.x < tab.rect.left + tab.rect.width) ??
          sequence?.tabs.at(-1);
        if (!sequence) return null;
        if (!hovered)
          return {
            kind: 'tab-insertion',
            destination: 'group',
            groupId: headerTarget.groupId,
            index: 0,
            anchorTabId: null,
            side: 'left',
            rect: emptyWorkspaceTabInsertionRect(sequence.railRect),
          };
        const insertion = resolveWorkspaceTabInsertionFromTabTarget(
          sequence.tabs,
          drag.tabId,
          hovered.tabId,
          point.x,
          hovered.rect,
        );
        return insertion
          ? {
              kind: 'tab-insertion',
              destination: 'group',
              groupId: headerTarget.groupId,
              index: insertion.index,
              anchorTabId: insertion.anchorTabId,
              side: insertion.side,
              rect: insertion.rect,
            }
          : null;
      }

      if (
        geometry.sidebar?.tabSequence &&
        workspaceDropRectContains(geometry.sidebar.tabSequence.railRect, point)
      ) {
        const sequence = geometry.sidebar?.tabSequence;
        const hovered =
          sequence?.tabs.find((tab) => point.x < tab.rect.left + tab.rect.width) ??
          sequence?.tabs.at(-1);
        if (!sequence || !canPlaceWorkspaceTabInSidebar(draggedTab)) return null;
        if (!hovered)
          return {
            kind: 'tab-insertion',
            destination: 'sidebar',
            index: 0,
            anchorTabId: null,
            side: 'left',
            rect: emptyWorkspaceTabInsertionRect(sequence.railRect),
          };
        const insertion = resolveWorkspaceTabInsertionFromTabTarget(
          sequence.tabs,
          drag.tabId,
          hovered.tabId,
          point.x,
          hovered.rect,
        );
        return insertion
          ? {
              kind: 'tab-insertion',
              destination: 'sidebar',
              index: insertion.index,
              anchorTabId: insertion.anchorTabId,
              side: insertion.side,
              rect: insertion.rect,
            }
          : null;
      }

      if (geometry.sidebar && workspaceDropRectContains(geometry.sidebar.panelRect, point)) {
        if (drag.source === 'sidebar') return null;
        if (!canPlaceWorkspaceTabInSidebar(draggedTab)) return null;
        const sequence = geometry.sidebar.tabSequence;
        if (sequence && workspaceDropRectContains(sequence.railRect, point)) return null;
        return { kind: 'sidebar', zone: 'center', rect: geometry.sidebar.panelRect };
      }

      const target = geometry.groups.find((group) =>
        workspaceDropRectContains(group.panelRect, point),
      );
      if (!target) return null;
      const sequence = target.tabSequence;
      if (sequence && workspaceDropRectContains(sequence.railRect, point)) return null;
      const zone = resolveWorkspaceTabDropZone(target.panelRect, target.bodyRect, point);
      if (!zone) return null;
      if (zone === 'center') {
        return drag.source === 'group' && drag.groupId === target.groupId
          ? null
          : {
              kind: 'group',
              groupId: target.groupId,
              zone,
              rect: resolveWorkspaceDropPreviewRect(target.panelRect, zone),
            };
      }
      const sourceGroup = drag.groupId ? groupsById.get(drag.groupId) : undefined;
      const emptiesOwnGroup =
        drag.source === 'group' &&
        drag.groupId === target.groupId &&
        sourceGroup?.tabIds.length === 1;
      if (emptiesOwnGroup || !canSplitWorkspaceGroup(props.session, target.groupId)) return null;
      return {
        kind: 'group',
        groupId: target.groupId,
        zone,
        rect: resolveWorkspaceDropPreviewRect(target.panelRect, zone),
      };
    },
    [groupsById, props.session, tabsById],
  );

  /** Commits exactly the insertion or area target shown by the active feedback. */
  const commitDrop = useCallback(
    (event: MorphingTabDragEvent): void => {
      const drag = sourceDragRef.current;
      if (!drag || drag.kind !== 'workspace-tab') {
        clearDrag();
        return;
      }

      const resolved = resolveDropPreview(event);
      let preserveInsertion = false;
      if (resolved?.kind === 'tab-insertion') {
        if (resolved.destination === 'sidebar') {
          props.onMoveTab(drag.tabId, { kind: 'sidebar', index: resolved.index });
          preserveInsertion = true;
        } else if (resolved.groupId) {
          props.onMoveTab(drag.tabId, {
            kind: 'group',
            groupId: resolved.groupId,
            index: resolved.index,
          });
          preserveInsertion = true;
        }
      } else if (resolved?.kind === 'sidebar') {
        props.onMoveTab(drag.tabId, { kind: 'sidebar' });
      } else if (resolved?.kind === 'group') {
        props.onMoveTab(
          drag.tabId,
          resolved.zone === 'center'
            ? { kind: 'group', groupId: resolved.groupId }
            : {
                kind: 'split',
                groupId: resolved.groupId,
                direction: resolved.zone,
                groupIdHint: WorkspaceTabGroupIdSchema.parse(crypto.randomUUID()),
              },
        );
      }
      if (!preserveInsertion) {
        clearDrag();
        return;
      }

      // Keep the destination gap for one paint so the committed item can replace
      // it at the same slot without a collapse-and-expand flash.
      setActiveTab(null);
      setDropPreview(null);
      externalSlotRef.current = null;
      lastDragEventRef.current = null;
      dragGeometryRef.current = null;
      sourceDragRef.current = null;
      pendingInsertionClearRef.current = requestAnimationFrame(() => {
        externalInsertionStore.clear(drag.sessionId);
        pendingInsertionClearRef.current = null;
      });
    },
    [clearDrag, externalInsertionStore, props.onMoveTab, resolveDropPreview],
  );
  const dragHandlerRef = useRef<(event: MorphingTabDragEvent) => boolean>(() => false);
  dragHandlerRef.current = (event) => {
    if (props.session.sidebar.openTools.some((tool) => tool === event.id)) return false;
    if (event.phase === 'start') {
      if (pendingInsertionClearRef.current !== null) {
        cancelAnimationFrame(pendingInsertionClearRef.current);
        pendingInsertionClearRef.current = null;
      }
      externalInsertionStore.clear();
      const group = props.session.tabGroups.find((candidate) =>
        candidate.tabIds.includes(event.id),
      );
      sourceDragRef.current = {
        kind: 'workspace-tab',
        sessionId: crypto.randomUUID(),
        tabId: event.id,
        source: group ? 'group' : 'sidebar',
        groupId: group?.id,
      };
      lastDragEventRef.current = event;
      dragGeometryRef.current = captureWorkspaceDropGeometry(layoutRootRef.current);
      return false;
    }
    const source = sourceDragRef.current;
    const geometry = dragGeometryRef.current;
    if (!source || !geometry) return false;
    if (event.phase === 'cancel') {
      clearDrag();
      return false;
    }
    lastDragEventRef.current = event;
    const rail =
      source.source === 'sidebar'
        ? geometry.sidebar?.tabSequence?.railRect
        : geometry.groups.find((group) => group.groupId === source.groupId)?.tabSequence?.railRect;
    const local = Boolean(rail && workspaceDropRectContains(rail, { x: event.x, y: event.y }));
    if (event.phase === 'end') {
      if (local) clearDrag();
      else commitDrop(event);
      return !local;
    }
    if (local) {
      externalInsertionStore.clear(source.sessionId);
      externalSlotRef.current = null;
      setActiveTab(null);
      setDropPreview(null);
      return false;
    }
    setActiveTab(tabsById.get(event.id) ?? null);
    const preview = resolveDropPreview(event);
    if (preview?.kind === 'tab-insertion') {
      const key =
        preview.destination === 'sidebar'
          ? sidebarInsertionTargetKey
          : preview.groupId
            ? groupInsertionTargetKey(preview.groupId)
            : null;
      if (key) {
        const insertionIndex =
          preview.destination === 'sidebar'
            ? props.session.sidebar.tabIds[preview.index]
              ? props.session.sidebar.itemOrder.indexOf(
                  props.session.sidebar.tabIds[preview.index]!,
                )
              : props.session.sidebar.itemOrder.length
            : preview.index;
        externalInsertionStore.set({
          key,
          insertion: {
            sessionId: source.sessionId,
            id: source.tabId,
            index: insertionIndex,
          },
        });
        const measuredSlot = externalSlotRef.current;
        const matchingSlot =
          measuredSlot?.key === key &&
          measuredSlot.rect.sessionId === source.sessionId &&
          measuredSlot.rect.id === source.tabId &&
          measuredSlot.rect.index === insertionIndex
            ? measuredSlot.rect
            : null;
        updateFloatingPreview(event, matchingSlot);
        setDropPreview((current) => (current === null ? current : null));
        return true;
      }
    }
    externalInsertionStore.clear(source.sessionId);
    externalSlotRef.current = null;
    updateFloatingPreview(event);
    setDropPreview((current) => (workspaceDropPreviewEqual(current, preview) ? current : preview));
    return true;
  };
  const handleTabDrag = useCallback(
    (event: MorphingTabDragEvent) => dragHandlerRef.current(event),
    [],
  );
  const childProps = useMemo(
    () => ({
      ...props,
      externalInsertionStore,
      onExternalInsertionRectChange: handleExternalInsertionRectChange,
      onTabDrag: handleTabDrag,
    }),
    [externalInsertionStore, handleExternalInsertionRectChange, handleTabDrag, props],
  );
  return (
    <>
      <div
        ref={layoutRootRef}
        className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden"
        data-workspace-tab-layout-root
      >
        <WorkspaceMainArea
          firstGroupId={leafIds[0]!}
          groupsById={groupsById}
          lastGroupId={leafIds.at(-1)!}
          props={childProps}
          tabsById={tabsById}
        />
        {/* Keep the Sidebar in layout so its width can transition to and from zero. */}
        <aside
          className={cn(
            'workspace-tools-sidebar relative flex min-w-0 shrink-0 select-none flex-col overflow-visible border-l border-edge',
            !props.sidebarVisible && 'border-transparent',
          )}
          data-workspace-tab-sidebar
          data-workspace-tools-sidebar
          style={{ width: props.sidebarWidth }}
          aria-hidden={!props.sidebarVisible}
          inert={!props.sidebarVisible}
        >
          {props.sidebarResizeHandle}
          <WorkspaceTabSidebar props={childProps} />
        </aside>
      </div>
      <WorkspaceGlobalDropOverlay preview={dropPreview} />
      {activeTab
        ? createPortal(
            <div
              ref={floatingRef}
              className="pointer-events-none fixed left-0 top-0 flex items-center gap-2 rounded-lg border bg-background px-3 shadow-overlay"
              style={{
                transform:
                  'translate3d(' +
                  floatingPositionRef.current.x +
                  'px,' +
                  floatingPositionRef.current.y +
                  'px,0)',
                width: floatingPositionRef.current.width,
                height: floatingPositionRef.current.height,
                zIndex: WORKSPACE_SURFACE_LAYERS.dragOverlay,
              }}
            >
              {props.renderTabIcon(activeTab)}
              <span className="truncate">{props.getTabTitle(activeTab)}</span>
            </div>,
            document.body,
          )
        : null}
    </>
  );
}

/** Stops unrelated persisted Workspace fields from entering the layout render path. */
export const WorkspaceTabLayout = memo(WorkspaceTabLayoutComponent, (previous, next) => {
  const previousSidebar = previous.session.sidebar;
  const nextSidebar = next.session.sidebar;
  return (
    previous.session.workspaceId === next.session.workspaceId &&
    previous.session.tabs === next.session.tabs &&
    previous.session.tabGroups === next.session.tabGroups &&
    previous.session.mainLayout === next.session.mainLayout &&
    previous.session.activeTabId === next.session.activeTabId &&
    previous.session.focusedGroupId === next.session.focusedGroupId &&
    previousSidebar.activeTool === nextSidebar.activeTool &&
    previousSidebar.openTools === nextSidebar.openTools &&
    previousSidebar.itemOrder === nextSidebar.itemOrder &&
    previousSidebar.activeTabId === nextSidebar.activeTabId &&
    previousSidebar.tabIds === nextSidebar.tabIds &&
    previous.mainMinWidth === next.mainMinWidth &&
    previous.mainAriaLabel === next.mainAriaLabel &&
    previous.sidebarAriaLabel === next.sidebarAriaLabel &&
    previous.sidebarVisible === next.sidebarVisible &&
    previous.sidebarWidth === next.sidebarWidth &&
    previous.sidebarResizeHandle === next.sidebarResizeHandle &&
    previous.sidebarTools === next.sidebarTools &&
    previous.startContent === next.startContent &&
    previous.endContent === next.endContent &&
    previous.emptyContent === next.emptyContent &&
    previous.createControl === next.createControl &&
    previous.renderTabContent === next.renderTabContent &&
    previous.renderTabIcon === next.renderTabIcon &&
    previous.getTabTitle === next.getTabTitle &&
    previous.onActivateTab === next.onActivateTab &&
    previous.onPinTab === next.onPinTab &&
    previous.onActivateTool === next.onActivateTool &&
    previous.onCloseTool === next.onCloseTool &&
    previous.onCloseTab === next.onCloseTab &&
    previous.onReorderSidebarTabs === next.onReorderSidebarTabs &&
    previous.onMoveTab === next.onMoveTab &&
    previous.onReorderTabs === next.onReorderTabs &&
    previous.onResizeSplit === next.onResizeSplit
  );
});
