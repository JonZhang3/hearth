import {
  createContext,
  useContext,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { createStore, useStore } from 'zustand';
import { HugeiconsIcon } from '@hugeicons/react';
import { MoreHorizontalIcon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuCheckboxItem,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useMorphingTabsToolbarWidth } from '@hearth/ui/components/motion/morphing-tabs';
import { useTranslation } from 'react-i18next';

type Action = {
  id: string;
  order: number;
  label: string;
  icon: typeof MoreHorizontalIcon;
  disabled?: boolean;
  selected?: boolean;
  onSelect: () => void;
};
type Entry = Action & { element: HTMLDivElement };
function createToolbarStore() {
  return createStore<{
    entries: Entry[];
    hidden: string[];
    anchor: HTMLButtonElement | null;
  }>(() => ({ entries: [], hidden: [], anchor: null }));
}
export const HeaderToolbarContext = createContext<ReturnType<typeof createToolbarStore> | null>(
  null,
);

/** Keeps launchers mounted while exposing overflowed actions through a single menu. */
export function HeaderToolbar({ children }: { children: ReactNode }) {
  const [store] = useState(createToolbarStore);
  const { entries, hidden } = useStore(store);
  const budget = useMorphingTabsToolbarWidth();
  const root = useRef<HTMLDivElement>(null);
  const more = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const pending = useRef<(() => void) | null>(null);
  const interactedOutside = useRef(false);
  const openOnPointerDown = useRef(false);
  const pendingFocus = useRef<HTMLElement | null>(null);
  const { t } = useTranslation();

  useLayoutEffect(() => {
    store.setState({ anchor: more.current });
    const element = root.current;
    const button = more.current;
    if (!element || !button) return;
    const measure = () => {
      const styles = element.ownerDocument.defaultView!.getComputedStyle(element);
      const gap = Number.parseFloat(styles.columnGap) || 0;
      const padding =
        (Number.parseFloat(styles.paddingLeft) || 0) +
        (Number.parseFloat(styles.paddingRight) || 0);
      const ordered = [...entries].sort((a, b) => a.order - b.order);
      const widths = ordered.map((entry) => entry.element.getBoundingClientRect().width);
      const width = (count: number, overflow: boolean) =>
        padding +
        widths.slice(0, count).reduce((a, b) => a + b, 0) +
        (overflow ? button.getBoundingClientRect().width : 0) +
        Math.max(0, count + Number(overflow) - 1) * gap;
      let count = ordered.length;
      if (width(count, false) > budget) {
        while (count > 0 && width(count, true) > budget) count--;
      }
      const next = ordered.slice(count).map((entry) => entry.id);
      const previous = store.getState().hidden;
      if (next.length === previous.length && next.every((id, index) => id === previous[index]))
        return;
      const focused = element.ownerDocument.activeElement;
      if (ordered.some((entry) => next.includes(entry.id) && entry.element.contains(focused)))
        pendingFocus.current = button;
      if (!next.length && focused === button)
        pendingFocus.current =
          ordered[0]?.element.querySelector<HTMLButtonElement>('button') ?? null;
      store.setState({ hidden: next });
      setOpen(false);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    observer.observe(button);
    entries.forEach((entry) => observer.observe(entry.element));
    return () => observer.disconnect();
  }, [budget, entries, store]);

  useLayoutEffect(() => {
    pendingFocus.current?.focus();
    pendingFocus.current = null;
  }, [hidden]);

  return (
    <HeaderToolbarContext.Provider value={store}>
      <div
        ref={root}
        data-header-toolbar
        className={`window-no-drag relative flex shrink-0 items-center gap-1.5 ${entries.length ? 'px-2' : ''}`}
      >
        {children}
        <ContextMenu open={open && hidden.length > 0} onOpenChange={setOpen} modal={false}>
          <Tooltip open={open ? false : undefined}>
            <ContextMenuTrigger asChild>
              <TooltipTrigger asChild>
                <Button
                  ref={more}
                  data-header-more
                  variant="ghost"
                  size="icon-sm"
                  className={`rounded-lg text-muted-foreground ${hidden.length ? '' : 'invisible absolute right-2'}`}
                  tabIndex={hidden.length ? 0 : -1}
                  aria-hidden={!hidden.length || undefined}
                  aria-label={t('common.moreActions')}
                  aria-haspopup="menu"
                  aria-expanded={open && hidden.length > 0}
                  onPointerDownCapture={() => {
                    openOnPointerDown.current = open;
                  }}
                  onPointerCancel={() => {
                    openOnPointerDown.current = false;
                  }}
                  onClick={(event) => {
                    // Outside dismissal may run before the trigger's click.
                    const close = open || (event.detail > 0 && openOnPointerDown.current);
                    openOnPointerDown.current = false;
                    if (close) {
                      setOpen(false);
                      return;
                    }
                    const button = event.currentTarget;
                    const host = button.ownerDocument.defaultView!;
                    if (event.detail === 0) {
                      button.dispatchEvent(
                        new host.KeyboardEvent('keydown', {
                          key: 'ContextMenu',
                          bubbles: true,
                          cancelable: true,
                        }),
                      );
                      return;
                    }
                    const rect = button.getBoundingClientRect();
                    button.dispatchEvent(
                      new host.MouseEvent('contextmenu', {
                        bubbles: true,
                        cancelable: true,
                        clientX: rect.right,
                        clientY: rect.bottom + 4,
                      }),
                    );
                  }}
                  onKeyDown={(event) => {
                    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
                    event.preventDefault();
                    if (open) return;
                    const host = event.currentTarget.ownerDocument.defaultView!;
                    event.currentTarget.dispatchEvent(
                      new host.KeyboardEvent('keydown', {
                        key: 'ContextMenu',
                        bubbles: true,
                        cancelable: true,
                      }),
                    );
                  }}
                >
                  <HugeiconsIcon icon={MoreHorizontalIcon} />
                </Button>
              </TooltipTrigger>
            </ContextMenuTrigger>
            <TooltipContent side="bottom">{t('common.moreActions')}</TooltipContent>
          </Tooltip>
          <ContextMenuContent
            side="left"
            className="min-w-48"
            onInteractOutside={() => {
              interactedOutside.current = true;
            }}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              const action = pending.current;
              pending.current = null;
              const target = store.getState().hidden.length
                ? more.current
                : entries[0]?.element.querySelector<HTMLButtonElement>('button');
              // Preserve the focus chosen by an outside pointer or keyboard interaction.
              if (!interactedOutside.current) target?.focus();
              interactedOutside.current = false;
              if (action) root.current?.ownerDocument.defaultView?.requestAnimationFrame(action);
            }}
          >
            <ContextMenuGroup>
              {[...entries]
                .sort((a, b) => a.order - b.order)
                .filter((entry) => hidden.includes(entry.id))
                .map((entry) => (
                  <ContextMenuCheckboxItem
                    key={entry.id}
                    checked={Boolean(entry.selected)}
                    disabled={entry.disabled}
                    onSelect={() => {
                      pending.current = entry.onSelect;
                    }}
                  >
                    <HugeiconsIcon icon={entry.icon} />
                    {entry.label}
                  </ContextMenuCheckboxItem>
                ))}
            </ContextMenuGroup>
          </ContextMenuContent>
        </ContextMenu>
      </div>
    </HeaderToolbarContext.Provider>
  );
}

/** A hidden launcher's panel can use the visible More button for anchoring and focus return. */
export function HeaderToolbarAction({
  children,
  ...action
}: Action & {
  children:
    ReactNode | ((state: { anchor: HTMLButtonElement | null; hidden: boolean }) => ReactNode);
}) {
  const store = useContext(HeaderToolbarContext);
  return store ? (
    <RegisteredAction {...action} store={store}>
      {children}
    </RegisteredAction>
  ) : (
    <>{typeof children === 'function' ? children({ anchor: null, hidden: false }) : children}</>
  );
}
function RegisteredAction({
  store,
  children,
  ...action
}: Action & {
  store: ReturnType<typeof createToolbarStore>;
  children:
    ReactNode | ((state: { anchor: HTMLButtonElement | null; hidden: boolean }) => ReactNode);
}) {
  const hidden = useStore(store, (state) => state.hidden.includes(action.id));
  const anchor = useStore(store, (state) => state.anchor);
  const element = useRef<HTMLDivElement>(null);
  const invoke = useRef(action.onSelect);
  invoke.current = action.onSelect;
  const { id, order, label, icon, disabled, selected } = action;
  useLayoutEffect(() => {
    if (!element.current) return;
    const entry = {
      id,
      order,
      label,
      icon,
      disabled,
      selected,
      element: element.current,
      onSelect: () => invoke.current(),
    };
    store.setState((state) => ({
      entries: [...state.entries.filter((value) => value.id !== id), entry],
    }));
    return () => {
      store.setState((state) => ({ entries: state.entries.filter((value) => value.id !== id) }));
    };
  }, [store, id, order, label, icon, disabled, selected]);
  return (
    <div
      ref={element}
      data-header-action={id}
      data-overflow={hidden}
      inert={hidden}
      className={
        hidden
          ? 'pointer-events-none invisible absolute right-2 flex w-max items-center'
          : 'flex shrink-0 items-center'
      }
    >
      {typeof children === 'function'
        ? children({ anchor: hidden ? anchor : null, hidden })
        : children}
    </div>
  );
}
