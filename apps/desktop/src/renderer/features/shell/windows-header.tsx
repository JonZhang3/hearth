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
import { WINDOWS_MENU_IDS, type WindowsMenuRequestId } from '../../../window-chrome';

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
  const focusAfterLayout = useRef(false);
  const [compact, setCompact] = useState(false);
  const buttons = useRef<Array<HTMLButtonElement | null>>([]);
  const previousFocus = useRef<HTMLElement | null>(null);
  const [active, setActive] = useState<WindowsMenuRequestId | null>(null);
  const [focused, setFocused] = useState(0);
  useWindowsHeader(header);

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
      if (
        next !== wasCompact &&
        (nav.contains(document.activeElement) || document.activeElement === compactButton.current)
      )
        focusAfterLayout.current = true;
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

  const openMenu = async (index: number | null) => {
    const button = compact || index === null ? compactButton.current : buttons.current[index];
    if (!button || active) return;
    const { x, bottom } = button.getBoundingClientRect();
    const menu = index === null ? 'application' : WINDOWS_MENU_IDS[index];
    setActive(menu);
    try {
      await window.hearth.system.openWindowsMenu(menu, x, bottom);
    } catch (error) {
      toast.error(String(error));
    } finally {
      setActive(null);
      if (document.activeElement === button) button.focus();
    }
  };

  useEffect(() => {
    let altOnly = false;
    const toggleMenuFocus = () => {
      if (
        menuBar.current?.contains(document.activeElement) ||
        (compactButton.current !== null && document.activeElement === compactButton.current)
      ) {
        previousFocus.current?.focus();
        return;
      }
      previousFocus.current = document.activeElement as HTMLElement;
      (compact ? compactButton.current : buttons.current[focused])?.focus();
    };
    const keydown = (event: KeyboardEvent) => {
      if (event.getModifierState('AltGraph') || event.ctrlKey || event.metaKey) {
        altOnly = false;
        return;
      }
      if (event.key === 'F10' && !event.altKey && !event.shiftKey) {
        altOnly = false;
        event.preventDefault();
        event.stopPropagation();
        if (!event.repeat) toggleMenuFocus();
        return;
      }
      if (event.key === 'Alt') {
        altOnly = !event.repeat;
        return;
      }
      altOnly = false;
      if (!event.altKey || event.shiftKey) return;
      const index = ['f', 'e', 'v', 'w'].indexOf(event.key.toLowerCase());
      if (index < 0) return;
      event.preventDefault();
      event.stopPropagation();
      previousFocus.current = document.activeElement as HTMLElement;
      setFocused(index);
      void openMenu(index);
    };
    const keyup = (event: KeyboardEvent) => {
      if (event.key !== 'Alt' || !altOnly) return;
      altOnly = false;
      event.preventDefault();
      toggleMenuFocus();
    };
    const blur = () => {
      altOnly = false;
    };
    window.addEventListener('keydown', keydown, true);
    window.addEventListener('keyup', keyup, true);
    window.addEventListener('blur', blur);
    return () => {
      window.removeEventListener('keydown', keydown, true);
      window.removeEventListener('keyup', keyup, true);
      window.removeEventListener('blur', blur);
    };
  }, [active, focused, compact]);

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
        {sidebar ? (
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
            <HugeiconsIcon
              // Hugeicons' left Open arrow points left (collapse); Close points right (expand).
              icon={sidebar.open ? PanelLeftOpenIcon : PanelLeftCloseIcon}
              aria-hidden="true"
            />
          </Button>
        ) : null}
        {compact ? (
          <button
            ref={compactButton}
            data-windows-menu-overflow
            aria-label={t('windowHeader.applicationMenu')}
            aria-haspopup="menu"
            aria-expanded={active !== null}
            className="window-no-drag focus-ring-inset transition-press flex size-8 shrink-0 items-center justify-center rounded-full text-muted-foreground hover:bg-state-hover hover:text-foreground aria-expanded:bg-raised"
            onMouseDown={(event) => event.preventDefault()}
            onClick={() => void openMenu(null)}
            onKeyDown={(event) => {
              if (event.key === 'ArrowDown') {
                event.preventDefault();
                void openMenu(null);
              } else if (event.key === 'Escape') {
                event.preventDefault();
                previousFocus.current?.focus();
              }
            }}
          >
            <HugeiconsIcon icon={MoreHorizontalIcon} className="size-4" />
          </button>
        ) : null}
        <nav
          ref={menuBar}
          inert={compact}
          aria-hidden={compact}
          role="menubar"
          aria-label={t('windowHeader.applicationMenu')}
          className={`window-no-drag flex w-max shrink-0 items-center gap-1 ${compact ? 'pointer-events-none invisible absolute' : ''}`}
        >
          {WINDOWS_MENU_IDS.map((menu, index) => (
            <button
              key={menu}
              ref={(element) => {
                buttons.current[index] = element;
              }}
              role="menuitem"
              aria-haspopup="menu"
              aria-expanded={active === menu}
              tabIndex={focused === index ? 0 : -1}
              className="focus-ring-inset transition-press rounded-full px-3 py-1 text-muted-foreground hover:bg-state-hover hover:text-foreground aria-expanded:bg-raised"
              onFocus={() => setFocused(index)}
              onMouseDown={(event) => event.preventDefault()}
              onClick={() => void openMenu(index)}
              onKeyDown={(event) => {
                if (event.key === 'ArrowRight' || event.key === 'ArrowLeft') {
                  event.preventDefault();
                  const next = (index + (event.key === 'ArrowRight' ? 1 : 3)) % 4;
                  setFocused(next);
                  buttons.current[next]?.focus();
                } else if (
                  event.key === 'ArrowDown' ||
                  event.key === 'Enter' ||
                  event.key === ' '
                ) {
                  event.preventDefault();
                  void openMenu(index);
                } else if (event.key === 'Escape') {
                  event.preventDefault();
                  previousFocus.current?.focus();
                  if (document.activeElement === event.currentTarget) event.currentTarget.blur();
                }
              }}
            >
              {t(`windowHeader.${menu}`)}
            </button>
          ))}
        </nav>
      </div>
    </header>
  );
}
