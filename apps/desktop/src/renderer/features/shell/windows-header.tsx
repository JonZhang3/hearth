import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubTrigger,
  DropdownMenuSubContent,
  DropdownMenuPortal,
} from '@hearth/ui/components/dropdown-menu';
import {
  WINDOWS_MENU_GROUPS,
  WINDOWS_MENU_SHORTCUTS,
  WINDOWS_EDIT_COMMANDS,
  WINDOWS_DEVELOPER_COMMANDS,
  type WindowsMenuCommand,
  type WindowsMenuState,
} from '../../../windows-menu';
import { captureMenuFocus } from './windows-menu-focus';
import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from '@hearth/ui/components/toast';
import { Button } from '@hearth/ui/components/button';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  MoreHorizontalIcon,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
} from '@hugeicons/core-free-icons';
import {
  WINDOWS_MENU_IDS,
  type WindowsMenuId,
  type WindowsMenuRequestId,
} from '../../../window-chrome';

/** CSS color tokens may use OKLCH; native chrome needs an sRGB hex color. */
function nativeColor(document: Document, color: string): string {
  const context = document.createElement('canvas').getContext('2d')!;
  context.fillStyle = color;
  context.fillRect(0, 0, 1, 1);
  return (
    '#' +
    [...context.getImageData(0, 0, 1, 1).data]
      .slice(0, 3)
      .map((channel) => channel.toString(16).padStart(2, '0'))
      .join('')
  );
}

/** Measure in the presenting document, including when this Header lives in a Portal. */
export function useWindowsHeader(header: RefObject<HTMLElement | null>): void {
  useLayoutEffect(() => {
    const element = header.current;
    if (window.hearth.getPlatform() !== 'win32' || !element) return;
    const document = element.ownerDocument;
    const host = document.defaultView!;
    const overlay = (
      host.navigator as Navigator & {
        windowControlsOverlay?: EventTarget & { visible: boolean; getTitlebarAreaRect(): DOMRect };
      }
    ).windowControlsOverlay;
    const syncGeometry = () => {
      if (!overlay) return;
      const rect = overlay.getTitlebarAreaRect();
      element.style.setProperty(
        '--windows-header-safe-width',
        `${overlay.visible && rect.width > 0 ? rect.width : host.innerWidth}px`,
      );
      element.style.setProperty('--windows-header-safe-x', `${overlay.visible ? rect.x : 0}px`);
    };
    let disposed = false;
    let lastAppearanceKey: string | undefined;
    let lastScale = host.devicePixelRatio;
    const syncAppearance = () => {
      // The splash covers the Header while the initial workspace is loading.
      // Keep native controls on that surface until it is actually removed.
      const surface = document.getElementById('startup-splash') ?? element;
      const style = host.getComputedStyle(surface);
      const key = `${style.backgroundColor}|${style.color}|${host.devicePixelRatio}`;
      if (key === lastAppearanceKey) return;
      lastAppearanceKey = key;
      void window.hearth.system
        .setWindowsHeaderAppearance({
          color: nativeColor(document, style.backgroundColor),
          symbolColor: nativeColor(document, style.color),
        })
        .catch((error) => {
          if (lastAppearanceKey === key) lastAppearanceKey = undefined;
          if (!disposed) toast.error(String(error));
        });
    };
    const syncResize = () => {
      syncGeometry();
      // Width/height changes only affect the DOM safe area. Native overlay height
      // depends on page zoom, which is reflected in this host's devicePixelRatio.
      if (lastScale !== host.devicePixelRatio || lastAppearanceKey === undefined) {
        lastScale = host.devicePixelRatio;
        syncAppearance();
      }
    };
    const observer = new MutationObserver(syncAppearance);
    observer.observe(document.documentElement, { attributes: true });
    observer.observe(document.body, { attributes: true, childList: true });
    const resizeObserver = new (host as Window & typeof globalThis).ResizeObserver(syncResize);
    resizeObserver.observe(element);
    // Detached documents clone stylesheets before the Header Portal mounts.
    document.addEventListener('load', syncAppearance, true);
    host.addEventListener('resize', syncResize);
    overlay?.addEventListener('geometrychange', syncGeometry);
    syncGeometry();
    syncAppearance();
    return () => {
      disposed = true;
      observer.disconnect();
      resizeObserver.disconnect();
      document.removeEventListener('load', syncAppearance, true);
      host.removeEventListener('resize', syncResize);
      overlay?.removeEventListener('geometrychange', syncGeometry);
    };
  }, [header]);
}

export type WindowsHeaderSidebar = { open: boolean; onToggle: () => void };

export function WindowsHeader({ sidebar }: { sidebar?: WindowsHeaderSidebar }) {
  const { t } = useTranslation();
  const header = useRef<HTMLElement>(null);
  const safeArea = useRef<HTMLDivElement>(null);
  const menuBar = useRef<HTMLElement>(null);
  const compactButton = useRef<HTMLButtonElement>(null);
  const sidebarButton = useRef<HTMLButtonElement>(null);
  const buttons = useRef<Array<HTMLButtonElement | null>>([]);
  const [compact, setCompact] = useState(false);
  const [focused, setFocused] = useState(0);
  const keyboardOpen = useRef(false);
  const focusLast = useRef(false);
  const [compactSub, setCompactSub] = useState<WindowsMenuId>();
  const [active, setActive] = useState<WindowsMenuRequestId | null>(null);
  const activeRef = useRef<WindowsMenuRequestId | null>(null);
  const [menuState, setMenuState] = useState<WindowsMenuState | null>(null);
  const editing = useRef<ReturnType<typeof captureMenuFocus> | null>(null);
  const sessionRevision = useRef(0);
  const focusAfterLayout = useRef(false);
  const altOnly = useRef(false);
  useWindowsHeader(header);

  function changeActive(value: WindowsMenuRequestId | null) {
    activeRef.current = value;
    setActive(value);
  }
  function captureEditingTarget() {
    if (!editing.current) editing.current = captureMenuFocus(document);
  }
  function openMenu(menu: WindowsMenuRequestId, keyboard = false) {
    keyboardOpen.current = keyboard;
    focusLast.current = false;
    if (menu !== 'application') setFocused(WINDOWS_MENU_IDS.indexOf(menu));
    if (!activeRef.current) {
      captureEditingTarget();
      const revision = ++sessionRevision.current;
      setMenuState(null);
      void window.hearth.system
        .getWindowsMenuState(editing.current?.guestId)
        .then((state) => {
          if (revision === sessionRevision.current && activeRef.current) setMenuState(state);
        })
        .catch((error) => {
          if (revision !== sessionRevision.current) return;
          closeMenu();
          toast.error(String(error));
        });
    }
    changeActive(menu);
  }
  function closeMenu() {
    changeActive(null);
    setCompactSub(undefined);
    sessionRevision.current++;
    setMenuState(null);
  }
  function triggerFor(menu: WindowsMenuRequestId) {
    return compact || menu === 'application'
      ? compactButton.current
      : buttons.current[WINDOWS_MENU_IDS.indexOf(menu)];
  }
  function dismiss(restoreTitle?: WindowsMenuRequestId) {
    closeMenu();
    if (restoreTitle) triggerFor(restoreTitle)?.focus({ preventScroll: true });
    else editing.current = null;
  }
  function toggleMenu(menu: WindowsMenuRequestId) {
    if (activeRef.current === menu) dismiss(menu);
    else openMenu(menu);
  }
  function moveMenu(index: number, direction: number) {
    const next = (index + direction + WINDOWS_MENU_IDS.length) % WINDOWS_MENU_IDS.length;
    setFocused(next);
    if (activeRef.current) openMenu(WINDOWS_MENU_IDS[next], true);
    else buttons.current[next]?.focus();
  }
  async function execute(command: WindowsMenuCommand) {
    const state = menuState;
    const target = editing.current;
    closeMenu();
    editing.current = null;
    if (!state) return;
    // Let Radix finish unmounting before restoring the input/Monaco/webview selection.
    await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
    if (WINDOWS_EDIT_COMMANDS.includes(command) && !target?.restore()) return;
    try {
      if (target?.execute?.(command)) return;
      await window.hearth.system.executeWindowsMenuCommand(state.sessionId, command);
    } catch (error) {
      toast.error(String(error));
    }
  }

  useLayoutEffect(() => {
    const area = safeArea.current!;
    const nav = menuBar.current!;
    let wasCompact = false;
    const measure = () => {
      const style = getComputedStyle(area);
      const available =
        area.clientWidth -
        parseFloat(style.paddingLeft) -
        parseFloat(style.paddingRight) -
        (sidebarButton.current
          ? sidebarButton.current.getBoundingClientRect().width + parseFloat(style.columnGap)
          : 0);
      const next = nav.getBoundingClientRect().width > available;
      if (next !== wasCompact) {
        focusAfterLayout.current =
          Boolean(activeRef.current) ||
          nav.contains(document.activeElement) ||
          document.activeElement === compactButton.current;
        closeMenu();
      }
      wasCompact = next;
      setCompact(next);
    };
    const observer = new ResizeObserver(measure);
    observer.observe(area);
    observer.observe(nav);
    measure();
    return () => observer.disconnect();
  }, [Boolean(sidebar)]);
  useLayoutEffect(() => {
    if (!focusAfterLayout.current) return;
    focusAfterLayout.current = false;
    (compact ? compactButton.current : buttons.current[focused])?.focus();
  }, [compact, focused]);

  useEffect(() => {
    const toggleMenuFocus = () => {
      if (
        activeRef.current ||
        menuBar.current?.contains(document.activeElement) ||
        (compactButton.current && document.activeElement === compactButton.current)
      ) {
        closeMenu();
        editing.current?.restore();
        editing.current = null;
      } else {
        captureEditingTarget();
        (compact ? compactButton.current : buttons.current[focused])?.focus();
      }
    };
    const keydown = (event: KeyboardEvent) => {
      if (event.getModifierState('AltGraph') || event.ctrlKey || event.metaKey) {
        altOnly.current = false;
        return;
      }
      if (event.key === 'F10' && !event.altKey && !event.shiftKey) {
        altOnly.current = false;
        event.preventDefault();
        event.stopPropagation();
        if (!event.repeat) toggleMenuFocus();
        return;
      }
      if (event.key === 'Alt') {
        altOnly.current = !event.repeat;
        return;
      }
      altOnly.current = false;
      if (!event.altKey || event.shiftKey) return;
      const index = ['f', 'e', 'v', 'w'].indexOf(event.key.toLowerCase());
      if (index < 0) return;
      event.preventDefault();
      event.stopPropagation();
      captureEditingTarget();
      setFocused(index);
      openMenu(compact ? 'application' : WINDOWS_MENU_IDS[index], true);
      if (compact) setCompactSub(WINDOWS_MENU_IDS[index]);
    };
    const keyup = (event: KeyboardEvent) => {
      if (event.key !== 'Alt' || !altOnly.current) return;
      altOnly.current = false;
      event.preventDefault();
      toggleMenuFocus();
    };
    const blur = () => {
      altOnly.current = false;
      dismiss();
    };
    // A new editing interaction invalidates a target saved by a prior menu-bar focus cycle.
    const pointerdown = (event: PointerEvent) => {
      if (!activeRef.current && !header.current?.contains(event.target as Node))
        editing.current = null;
    };
    window.addEventListener('keydown', keydown, true);
    window.addEventListener('keyup', keyup, true);
    window.addEventListener('blur', blur);
    const focusin = (event: FocusEvent) => {
      if (!activeRef.current && !header.current?.contains(event.target as Node))
        editing.current = null;
    };
    document.addEventListener('pointerdown', pointerdown, true);
    document.addEventListener('focusin', focusin, true);
    return () => {
      window.removeEventListener('keydown', keydown, true);
      window.removeEventListener('keyup', keyup, true);
      window.removeEventListener('blur', blur);
      document.removeEventListener('pointerdown', pointerdown, true);
      document.removeEventListener('focusin', focusin, true);
    };
  }, [compact, focused]);

  useEffect(() => {
    if (!active || !menuState || !keyboardOpen.current) return;
    const frame = requestAnimationFrame(() => {
      const selector = compactSub
        ? `[data-windows-submenu="${compactSub}"]`
        : `[data-windows-menu="${active}"]`;
      const commands = document.querySelectorAll<HTMLElement>(
        `${selector} [role="menuitem"]:not([aria-disabled="true"])`,
      );
      commands[focusLast.current ? commands.length - 1 : 0]?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [active, menuState, compactSub]);

  useEffect(
    () => () => {
      activeRef.current = null;
      sessionRevision.current++;
    },
    [],
  );

  function items(menu: WindowsMenuId) {
    const entries = WINDOWS_MENU_GROUPS[menu].filter(
      (command) =>
        command === null ||
        !WINDOWS_DEVELOPER_COMMANDS.includes(command) ||
        menuState?.commands.includes(command),
    );
    return entries.map((command, index) =>
      command === null ? (
        index > 0 && entries[index - 1] !== null ? (
          <DropdownMenuSeparator key={index} />
        ) : null
      ) : (
        <DropdownMenuItem
          key={command}
          data-windows-command={command}
          className="gap-6"
          disabled={!menuState?.commands.includes(command)}
          onSelect={() => void execute(command)}
        >
          {t(`windowHeader.commands.${command}`)}
          {WINDOWS_MENU_SHORTCUTS[command] && (
            <DropdownMenuShortcut className="shrink-0 whitespace-nowrap">
              {WINDOWS_MENU_SHORTCUTS[command]}
            </DropdownMenuShortcut>
          )}
        </DropdownMenuItem>
      ),
    );
  }
  function dropdown(menu: WindowsMenuRequestId, index: number) {
    const folded = menu === 'application';
    return (
      <DropdownMenu
        key={menu}
        modal={false}
        open={active === menu}
        onOpenChange={(open) => {
          if (open) openMenu(menu);
          else if (activeRef.current === menu) dismiss();
        }}
      >
        <DropdownMenuTrigger asChild>
          <button
            ref={(element) => {
              if (folded) compactButton.current = element;
              else buttons.current[index] = element;
            }}
            data-windows-menu-trigger={menu}
            data-windows-menu-overflow={folded ? '' : undefined}
            role={folded ? undefined : 'menuitem'}
            aria-label={folded ? t('windowHeader.applicationMenu') : undefined}
            tabIndex={folded || focused === index ? 0 : -1}
            className={
              folded
                ? 'window-no-drag focus-ring-inset transition-press flex size-8 shrink-0 items-center justify-center rounded-lg text-muted-foreground hover:bg-state-hover hover:text-foreground aria-expanded:bg-raised'
                : 'focus-ring-inset transition-press rounded-lg px-3 py-1 text-muted-foreground hover:bg-state-hover hover:text-foreground aria-expanded:bg-raised'
            }
            onFocus={() => {
              if (!folded) setFocused(index);
            }}
            onPointerDown={(event) => {
              if (event.button !== 0 || event.ctrlKey) return;
              captureEditingTarget();
              // Own toggling on click, including repeated clicks and synthetic keyboard clicks.
              event.preventDefault();
            }}
            onPointerEnter={(event) => {
              if (
                event.pointerType !== 'touch' &&
                activeRef.current &&
                activeRef.current !== menu
              ) {
                setFocused(index);
                openMenu(menu);
              }
            }}
            onClick={() => toggleMenu(menu)}
            onKeyDown={(event) => {
              if (!folded && (event.key === 'ArrowRight' || event.key === 'ArrowLeft')) {
                event.preventDefault();
                moveMenu(index, event.key === 'ArrowRight' ? 1 : -1);
              } else if (['ArrowDown', 'ArrowUp', 'Enter', ' '].includes(event.key)) {
                event.preventDefault();
                if ((event.key === 'Enter' || event.key === ' ') && activeRef.current === menu)
                  dismiss(menu);
                else {
                  openMenu(menu, true);
                  focusLast.current = event.key === 'ArrowUp';
                }
              } else if (event.key === 'Escape') {
                event.preventDefault();
                closeMenu();
                editing.current?.restore();
                editing.current = null;
              }
            }}
          >
            {folded ? (
              <HugeiconsIcon icon={MoreHorizontalIcon} className="size-4" />
            ) : (
              t(`windowHeader.${menu}`)
            )}
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          data-windows-menu={menu}
          className="window-no-drag w-max min-w-44 max-w-[calc(100vw-1rem)]"
          side="bottom"
          sideOffset={4}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onInteractOutside={(event) => {
            if ((event.target as Element)?.closest('[data-windows-menu-trigger]'))
              event.preventDefault();
          }}
          onEscapeKeyDown={(event) => {
            event.preventDefault();
            dismiss(menu);
          }}
          onKeyDown={(event) => {
            if (!folded && (event.key === 'ArrowRight' || event.key === 'ArrowLeft')) {
              event.preventDefault();
              event.stopPropagation();
              moveMenu(index, event.key === 'ArrowRight' ? 1 : -1);
            }
          }}
        >
          {folded
            ? WINDOWS_MENU_IDS.map((id) => (
                <DropdownMenuSub
                  key={id}
                  open={compactSub === id}
                  onOpenChange={(open) =>
                    setCompactSub((current) => (open ? id : current === id ? undefined : current))
                  }
                >
                  <DropdownMenuSubTrigger>{t(`windowHeader.${id}`)}</DropdownMenuSubTrigger>
                  <DropdownMenuPortal>
                    <DropdownMenuSubContent
                      data-windows-submenu={id}
                      className="window-no-drag w-max min-w-44 max-w-[calc(100vw-1rem)]"
                    >
                      {items(id)}
                    </DropdownMenuSubContent>
                  </DropdownMenuPortal>
                </DropdownMenuSub>
              ))
            : items(menu)}
        </DropdownMenuContent>
      </DropdownMenu>
    );
  }
  return (
    <header
      ref={header}
      data-windows-header
      className="windows-header window-drag-region bg-canvas text-foreground shrink-0 select-none"
    >
      <div
        ref={safeArea}
        className="windows-header-safe-area relative flex h-full items-center gap-1 overflow-hidden px-2"
      >
        {sidebar && (
          <Button
            ref={sidebarButton}
            data-slot="sidebar-trigger"
            variant="ghost"
            size="icon-sm"
            className="window-no-drag shrink-0 text-muted-foreground aria-expanded:not-hover:not-active:bg-transparent aria-expanded:not-hover:not-active:text-muted-foreground"
            aria-label={t('navigation.toggleSidebar')}
            aria-expanded={sidebar.open}
            onClick={sidebar.onToggle}
          >
            <HugeiconsIcon icon={sidebar.open ? PanelLeftOpenIcon : PanelLeftCloseIcon} />
          </Button>
        )}
        {compact && dropdown('application', 0)}
        <nav
          ref={menuBar}
          inert={compact}
          aria-hidden={compact}
          role="menubar"
          aria-label={t('windowHeader.applicationMenu')}
          className={`window-no-drag flex w-max shrink-0 items-center gap-1 ${compact ? 'pointer-events-none invisible absolute' : ''}`}
        >
          {WINDOWS_MENU_IDS.map((menu, index) => dropdown(menu, index))}
        </nav>
      </div>
    </header>
  );
}
