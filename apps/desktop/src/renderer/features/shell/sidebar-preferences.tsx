import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import {
  DndContext,
  DragOverlay,
  PointerSensor,
  pointerWithin,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
  type DragMoveEvent,
  type CollisionDetection,
  type Modifier,
} from '@dnd-kit/core';
import { HugeiconsIcon } from '@hugeicons/react';
import { PinIcon, ArrowUp01Icon, ArrowDown01Icon } from '@hugeicons/core-free-icons';
import { ContextMenuItem, ContextMenuSeparator } from '@hearth/ui/components/context-menu';
import { toast } from '@hearth/ui/components/sonner';
import {
  sidebarTargetKey,
  type SidebarState,
  type SidebarTarget,
  type SidebarMoveInput,
  type ProjectWithWorkspaces,
} from '@hearth/contracts';

const EMPTY: SidebarState = { projectOrder: [], workspaceOrders: {}, pins: [] };
type Region = SidebarMoveInput['region'];
interface DragRow {
  target: SidebarTarget;
  region: Region;
  scope: string;
  title: string;
  icon: ReactNode;
  header?: React.RefObject<HTMLElement | null>;
}
interface Drop {
  key: string;
  before: boolean;
}
interface Preferences {
  state: SidebarState;
  busy: boolean;
  active?: DragRow;
  drop?: Drop;
  siblings(target: SidebarTarget, region: Region): SidebarTarget[];
  scope(target: SidebarTarget, region: Region): string;
  pin(target: SidebarTarget): void;
  move(input: SidebarMoveInput): void;
}
const Context = createContext<Preferences | null>(null);
export const useSidebarPreferences = () => useContext(Context)!;
const rowKey = (region: Region, target: SidebarTarget) => `${region}:${sidebarTargetKey(target)}`;

/** Navigation buttons can drag; embedded actions and editable controls cannot. */
class SidebarPointerSensor extends PointerSensor {
  static activators = [
    {
      eventName: 'onPointerDown' as const,
      handler: ({ nativeEvent: event }: React.PointerEvent) => {
        if (!event.isPrimary || event.button !== 0) return false;
        const element = event.target as HTMLElement;
        const control = element.closest(
          'button, a, input, textarea, select, [contenteditable="true"], [role="menuitem"]',
        );
        return !control || control.hasAttribute('data-sidebar-drag-surface');
      },
    },
  ];
}
const previewAtPointer: Modifier = ({ activatorEvent, activeNodeRect, transform }) => {
  if (!activeNodeRect || !activatorEvent || !('clientX' in activatorEvent)) return transform;
  const pointer = activatorEvent as PointerEvent;
  return {
    ...transform,
    x: transform.x + pointer.clientX - activeNodeRect.left + 12,
    y: transform.y + pointer.clientY - activeNodeRect.top + 12,
  };
};

/** Shares durable preferences and one drag session across both Sidebar regions. */
export function SidebarPreferencesProvider({
  projects,
  children,
}: {
  projects: ProjectWithWorkspaces[];
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const [state, setState] = useState<SidebarState>(EMPTY);
  const [busy, setBusy] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const pending = useRef(false);
  const request = useRef(0);
  const mounted = useRef(false);
  const landingRef = useRef<Drop | undefined>(undefined);
  const [active, setActive] = useState<DragRow>();
  const [drop, setDrop] = useState<Drop>();
  const refresh = useCallback(async () => {
    const generation = ++request.current;
    try {
      const value = await window.hearth.getSidebarState();
      if (mounted.current && generation === request.current) {
        setState(value);
        setLoaded(true);
      }
    } catch {
      if (mounted.current && generation === request.current)
        toast.error(t('navigation.sidebarUpdateFailed'));
    }
  }, [t]);
  useEffect(() => {
    mounted.current = true;
    void refresh();
    const unsubscribe = window.hearth.onSidebarChanged(() => void refresh());
    const restart = window.hearth.lifecycle.onRuntimeRestart(() => void refresh());
    return () => {
      mounted.current = false;
      ++request.current;
      unsubscribe();
      restart();
    };
  }, [refresh]);
  useEffect(() => {
    if (mounted.current) void refresh();
  }, [projects, refresh]);
  const mutate = async (operation: () => Promise<SidebarState>) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    ++request.current;
    try {
      const committed = await operation();
      ++request.current;
      if (mounted.current) setState(committed);
      await refresh();
    } catch {
      toast.error(t('navigation.sidebarUpdateFailed'));
    } finally {
      pending.current = false;
      if (mounted.current) setBusy(false);
    }
  };
  const siblings = (target: SidebarTarget, region: Region): SidebarTarget[] => {
    if (region === 'pins') return state.pins.map((pin) => pin.target);
    if (target.kind === 'project')
      return orderByIds(projects, state.projectOrder, (entry) => entry.project.id)
        .filter(
          (entry) =>
            !state.pins.some(
              (pin) => pin.target.kind === 'project' && pin.target.id === entry.project.id,
            ),
        )
        .map((entry) => ({
          kind: 'project',
          id: entry.project.id,
        }));
    const project = projects.find((entry) =>
      entry.workspaces.some((workspace) => workspace.id === target.id),
    );
    return project
      ? orderByIds(
          project.workspaces,
          state.workspaceOrders[project.project.id] ?? [],
          (workspace) => workspace.id,
        )
          .filter(
            (workspace) =>
              !state.pins.some(
                (pin) => pin.target.kind === 'workspace' && pin.target.id === workspace.id,
              ),
          )
          .map((workspace) => ({ kind: 'workspace', id: workspace.id }))
      : [];
  };
  const scope = (target: SidebarTarget, region: Region) =>
    region === 'pins'
      ? 'pins'
      : target.kind === 'project'
        ? 'projects'
        : `workspaces:${projects.find((entry) => entry.workspaces.some((workspace) => workspace.id === target.id))?.project.id}`;
  const move = (input: SidebarMoveInput) => {
    void mutate(() => window.hearth.moveSidebarItem(input));
  };
  const collision: CollisionDetection = (args) => {
    const containers = args.droppableContainers.filter((container) => {
      if (container.data.current?.scope !== args.active.data.current?.scope) return false;
      const viewport = container.node.current
        ?.closest('[data-sidebar="content"]')
        ?.getBoundingClientRect();
      const pointer = args.pointerCoordinates;
      // Expanded containers may extend behind the fixed header or footer after scrolling.
      return (
        !viewport ||
        (!!pointer &&
          pointer.x >= viewport.left &&
          pointer.x <= viewport.right &&
          pointer.y >= viewport.top &&
          pointer.y <= viewport.bottom)
      );
    });
    // Virtual rows move via ancestor transforms without resizing. Read mounted containers at
    // collision time instead of using cached rectangles from before an automatic scroll.
    const rects = new Map(args.droppableRects);
    for (const container of containers) {
      const node = container.node.current;
      if (node) rects.set(container.id, node.getBoundingClientRect());
    }
    const hits = pointerWithin({ ...args, droppableContainers: containers, droppableRects: rects });
    const id = hits[0]?.id;
    const container = containers.find((entry) => entry.id === id);
    const rect =
      (container?.data.current as DragRow | undefined)?.header?.current?.getBoundingClientRect() ??
      (id === undefined ? undefined : rects.get(id));
    landingRef.current =
      rect && args.pointerCoordinates && id !== args.active.id
        ? { key: String(id), before: args.pointerCoordinates.y < rect.top + rect.height / 2 }
        : undefined;
    return hits;
  };
  const destination = (event: DragMoveEvent): Drop | undefined => {
    if (!event.over || event.over.id === event.active.id) return;
    const source = event.active.data.current as DragRow;
    const target = event.over.data.current as DragRow;
    if (!source?.target || !target?.target || source.scope !== target.scope) return;
    const landing = landingRef.current?.key === event.over.id ? landingRef.current : undefined;
    if (!landing) return;
    const list = siblings(source.target, source.region);
    const sourceIndex = list.findIndex(
      (item) => sidebarTargetKey(item) === sidebarTargetKey(source.target),
    );
    const remaining = list.filter((_, index) => index !== sourceIndex);
    const targetIndex = remaining.findIndex(
      (item) => sidebarTargetKey(item) === sidebarTargetKey(target.target),
    );
    // Adjacent edges can describe the current order; do not advertise or persist a no-op.
    if (
      sourceIndex < 0 ||
      targetIndex < 0 ||
      targetIndex + (landing.before ? 0 : 1) === sourceIndex
    )
      return;
    return landing;
  };
  const sensors = useSensors(
    useSensor(SidebarPointerSensor, { activationConstraint: { distance: 6 } }),
  );
  return (
    <Context.Provider
      value={{
        state,
        busy: busy || !loaded,
        active,
        drop,
        siblings,
        scope,
        move,
        pin: (target) => {
          void mutate(() =>
            window.hearth.pinSidebarItem({
              target,
              pinned: !state.pins.some(
                (pin) => sidebarTargetKey(pin.target) === sidebarTargetKey(target),
              ),
            }),
          );
        },
      }}
    >
      <DndContext
        sensors={sensors}
        collisionDetection={collision}
        accessibility={{
          announcements: {
            onDragStart: ({ active }) =>
              t('navigation.sortStarted', { title: active.data.current?.title }),
            onDragOver: () => undefined,
            onDragEnd: () => t('navigation.sortEnded'),
            onDragCancel: () => t('navigation.sortCanceled'),
          },
        }}
        onDragStart={(event) => {
          setActive(event.active.data.current as DragRow);
          setDrop(undefined);
        }}
        onDragMove={(event) => setDrop(destination(event))}
        onDragOver={(event) => setDrop(destination(event))}
        onDragCancel={() => {
          setActive(undefined);
          setDrop(undefined);
        }}
        onDragEnd={(event) => {
          const landing = destination(event);
          const source = event.active.data.current as DragRow;
          if (landing && event.over && source?.target) {
            const list = siblings(source.target, source.region);
            const target = (event.over.data.current as DragRow).target;
            const sourceExists = list.some(
              (item) => sidebarTargetKey(item) === sidebarTargetKey(source.target),
            );
            const remaining = list.filter(
              (item) => sidebarTargetKey(item) !== sidebarTargetKey(source.target),
            );
            const index = remaining.findIndex(
              (item) => sidebarTargetKey(item) === sidebarTargetKey(target),
            );
            if (sourceExists && index >= 0)
              move({
                region: source.region,
                target: source.target,
                before: remaining[index + (landing.before ? 0 : 1)] ?? null,
              });
          }
          setActive(undefined);
          setDrop(undefined);
        }}
      >
        {children}
        <DragOverlay dropAnimation={null} modifiers={[previewAtPointer]}>
          {active ? (
            <div className="pointer-events-none flex h-8 w-max max-w-60 items-center gap-2 rounded-card border border-edge bg-raised px-3 text-foreground shadow-overlay">
              <span className="shrink-0">{active.icon}</span>
              <span className="truncate">{active.title}</span>
            </div>
          ) : null}
        </DragOverlay>
      </DndContext>
    </Context.Provider>
  );
}

/** Leaves unknown/new identities at the end in their existing domain order. */
export function orderByIds<T>(
  items: readonly T[],
  order: readonly string[],
  key: (item: T) => string,
): T[] {
  const positions = new Map(order.map((id, index) => [id, index]));
  return [...items].sort(
    (a, b) => (positions.get(key(a)) ?? Infinity) - (positions.get(key(b)) ?? Infinity),
  );
}

/** Paints outside disclosure clipping while following scrolling and animated container bounds. */
function SidebarInsertionMarker({
  node,
  before,
  id,
}: {
  node: HTMLElement;
  before: boolean;
  id: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    let frame = 0;
    const update = () => {
      const marker = ref.current;
      if (!marker) return;
      const bounds = node.getBoundingClientRect();
      const edge = before ? bounds.top : bounds.bottom;
      const viewport = node.closest('[data-sidebar="content"]')?.getBoundingClientRect();
      marker.style.display =
        node.isConnected && (!viewport || (edge >= viewport.top && edge <= viewport.bottom))
          ? ''
          : 'none';
      marker.style.left = `${bounds.left + 4}px`;
      marker.style.top = `${edge - 1}px`;
      marker.style.width = `${Math.max(0, bounds.width - 8)}px`;
      frame = requestAnimationFrame(update);
    };
    update();
    return () => cancelAnimationFrame(frame);
  }, [node, before]);
  return createPortal(
    <div
      ref={ref}
      data-sidebar-insertion={id}
      aria-hidden="true"
      className="pointer-events-none fixed z-50 h-0.5 bg-primary"
    >
      <span className="absolute -left-1 -top-[3px] size-2 rounded-full border-2 border-primary bg-panel" />
    </div>,
    document.body,
  );
}

/** Keeps dragging on the header while container drop bounds include expanded descendants. */
export function SidebarDragRow({
  target,
  region = 'tree',
  title,
  icon,
  children,
}: {
  target: SidebarTarget;
  region?: Region;
  title: string;
  icon: ReactNode;
  children: ReactNode;
}) {
  const prefs = useSidebarPreferences();
  const id = rowKey(region, target);
  const header = useRef<HTMLElement | null>(null);
  const data: DragRow = { target, region, title, icon, header, scope: prefs.scope(target, region) };
  const {
    setNodeRef: setDragRef,
    listeners,
    isDragging,
  } = useDraggable({ id, data, disabled: prefs.busy });
  const { setNodeRef: setDropRef } = useDroppable({ id, data, disabled: prefs.busy });
  const dropNode = useRef<HTMLElement | null>(null);
  const marker = prefs.drop?.key === id ? prefs.drop : undefined;
  return (
    <div
      ref={(node) => {
        setDragRef(node);
        header.current = node;
        dropNode.current =
          target.kind === 'workspace'
            ? (node?.closest<HTMLElement>('[data-sidebar-drop-container]') ?? node)
            : ([
                ...(node
                  ?.closest('[data-sidebar-virtual-list]')
                  ?.querySelectorAll<HTMLElement>('[data-sidebar-group]') ?? []),
              ].find((group) => group.dataset.sidebarGroup === target.id) ?? node);
        setDropRef(dropNode.current);
      }}
      {...listeners}
      data-sidebar-row={id}
      className="relative min-w-0"
      onClickCapture={(event) => {
        if (prefs.active) {
          event.preventDefault();
          event.stopPropagation();
        }
      }}
    >
      <div className={isDragging ? 'opacity-30' : undefined}>{children}</div>
      {marker && dropNode.current ? (
        <SidebarInsertionMarker node={dropNode.current} before={marker.before} id={id} />
      ) : null}
    </div>
  );
}

/** Shared menu actions keep mouse and keyboard ordering equivalent. */
export function SidebarOrderMenu({
  target,
  region = 'tree',
}: {
  target: SidebarTarget;
  region?: Region;
}) {
  const { t } = useTranslation();
  const prefs = useSidebarPreferences();
  const pinned = prefs.state.pins.some(
    (pin) => sidebarTargetKey(pin.target) === sidebarTargetKey(target),
  );
  const list = prefs.siblings(target, region);
  const index = list.findIndex((item) => sidebarTargetKey(item) === sidebarTargetKey(target));
  return (
    <>
      <ContextMenuItem disabled={prefs.busy} onSelect={() => prefs.pin(target)}>
        <HugeiconsIcon icon={PinIcon} />
        {t(pinned ? 'navigation.unpin' : 'navigation.pin')}
      </ContextMenuItem>
      <ContextMenuItem
        disabled={prefs.busy || index <= 0}
        onSelect={() => prefs.move({ region, target, before: list[index - 1]! })}
      >
        <HugeiconsIcon icon={ArrowUp01Icon} />
        {t('navigation.moveUp')}
      </ContextMenuItem>
      <ContextMenuItem
        disabled={prefs.busy || index < 0 || index >= list.length - 1}
        onSelect={() => prefs.move({ region, target, before: list[index + 2] ?? null })}
      >
        <HugeiconsIcon icon={ArrowDown01Icon} />
        {t('navigation.moveDown')}
      </ContextMenuItem>
      {region === 'tree' ? <ContextMenuSeparator /> : null}
    </>
  );
}
