'use client';
// beui.dev/components/motion/popover

import { FocusScope } from '@radix-ui/react-focus-scope';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import {
  type FocusEvent as ReactFocusEvent,
  cloneElement,
  createContext,
  isValidElement,
  type ReactElement,
  type ReactNode,
  type Ref,
  type PointerEvent as ReactPointerEvent,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';
import {
  resolvePopoverPosition,
  type PopoverAlign as Align,
  type PopoverSide as Side,
  usePopoverPortalPosition,
} from './popover-position';
import { EASE_DISMISS, EASE_OUT, SPRING_LAYOUT, SPRING_PANEL } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';

type MorphContextValue = {
  open: boolean;
  setOpen: (open: boolean) => void;
  toggle: () => void;
  triggerId: string;
  contentId: string;
  /** The element the panel measures against — see `registerTrigger`. */
  triggerRef: React.MutableRefObject<HTMLElement | null>;
  registerTrigger: (node: HTMLElement | null) => void;
  contentRef: React.MutableRefObject<HTMLDivElement | null>;
  trapFocusRef: React.MutableRefObject<boolean>;
};

const MorphContext = createContext<MorphContextValue | null>(null);

function useMorphContext(component: string) {
  const ctx = useContext(MorphContext);
  if (!ctx) throw new Error(`${component} must be used within <MorphPopover>`);
  return ctx;
}

export interface MorphPopoverProps {
  /** Visible anchor used when a launcher is moved into an overflow menu. */
  anchorElement?: HTMLElement | null;
  children: ReactNode;
  /** Controlled open state. */
  open?: boolean;
  /** Uncontrolled initial open state. */
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
}

/**
 * A popover whose panel morphs open from the trigger corner: it's laid out at
 * full size but clipped to the corner nearest the trigger, then unclips as one
 * piece. Closes on outside pointer / Escape. Controlled or uncontrolled.
 */
export function MorphPopover({
  children,
  anchorElement,
  open: controlledOpen,
  defaultOpen = false,
  onOpenChange,
  className,
}: MorphPopoverProps) {
  const { window: hostWindow, document: hostDocument } = useHostEnvironment();
  const baseId = useId();
  const [root, setRoot] = useState<HTMLDivElement | null>(null);
  const [trigger, setTrigger] = useState<HTMLElement | null>(null);
  const contentRef = useRef<HTMLDivElement | null>(null);
  const trapFocusRef = useRef(false);
  const [internalOpen, setInternalOpen] = useState(defaultOpen);
  const controlled = controlledOpen !== undefined;
  const open = controlled ? controlledOpen : internalOpen;

  const setOpen = useCallback(
    (next: boolean) => {
      if (!controlled) setInternalOpen(next);
      onOpenChange?.(next);
    },
    [controlled, onOpenChange],
  );
  const toggle = useCallback(() => setOpen(!open), [setOpen, open]);

  // A trigger normally registers itself through MorphPopoverTrigger. It can't
  // when something else already clones the element — a Tooltip wrapping the
  // button, say — and an unregistered trigger leaves the panel with nothing to
  // measure against, so it renders permanently invisible. The root boxes the
  // trigger exactly (the content portals out of it), so it stands in until a
  // real trigger registers, and stands in again if that one unmounts. Both are
  // state, so a trigger arriving while the panel is open re-anchors it.
  const anchorRef = useMemo<React.MutableRefObject<HTMLElement | null>>(
    () => ({ current: anchorElement ?? trigger ?? root }),
    [anchorElement, root, trigger],
  );

  // The panel is a `role="dialog"` and goes inert the moment it closes, so
  // focus cannot be left sitting inside it: a dismissal hands it back to the
  // trigger, the way the ARIA dialog pattern asks. A pointer dismissal takes
  // the focus onward itself when it lands on something focusable — this only
  // catches the case where it would otherwise be stranded. When no trigger has
  // registered, the root anchor stands in only if it can actually hold focus;
  // there is nowhere better than where the keyboard already is, so leave it.
  const close = useCallback(() => {
    setOpen(false);
    const focused = hostDocument.activeElement;
    const inPanel = focused !== null && contentRef.current?.contains(focused);
    if (!inPanel) return;
    if (trapFocusRef.current) return;
    const restore = anchorElement ?? trigger ?? (root && root.tabIndex >= 0 ? root : null);
    restore?.focus();
  }, [anchorElement, root, setOpen, trigger, hostDocument]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      e.stopPropagation();
      close();
    };
    const onPointer = (e: PointerEvent) => {
      // Judge "outside" by the event path captured at dispatch, not by the target's current
      // ancestry: React handlers run before this window listener and may re-render synchronously,
      // detaching the pressed node (a slider step decoration, say) — `contains()` would then
      // misread a press inside the panel as an outside press and close it.
      const path = e.composedPath();
      const content = contentRef.current;
      if (root && !path.includes(root) && !(content && path.includes(content))) close();
    };
    hostWindow.addEventListener('keydown', onKey);
    hostWindow.addEventListener('pointerdown', onPointer);
    return () => {
      hostWindow.removeEventListener('keydown', onKey);
      hostWindow.removeEventListener('pointerdown', onPointer);
    };
  }, [open, root, close, hostWindow]);

  const ctx = useMemo<MorphContextValue>(
    () => ({
      open,
      setOpen,
      toggle,
      triggerId: `${baseId}-trigger`,
      contentId: `${baseId}-content`,
      triggerRef: anchorRef,
      registerTrigger: setTrigger,
      contentRef,
      trapFocusRef,
    }),
    [open, setOpen, toggle, baseId, anchorRef],
  );

  return (
    <MorphContext.Provider value={ctx}>
      <div ref={setRoot} className={cn('relative inline-flex', className)}>
        {children}
      </div>
    </MorphContext.Provider>
  );
}

export interface MorphPopoverTriggerProps {
  children: ReactElement;
}

function mergeRefs<T>(...refs: Array<Ref<T> | undefined>) {
  return (node: T | null) => {
    for (const ref of refs) {
      if (typeof ref === 'function') ref(node);
      else if (ref && typeof ref === 'object')
        (ref as React.MutableRefObject<T | null>).current = node;
    }
  };
}

/** Wraps a single element, toggling the popover on click. */
export function MorphPopoverTrigger({ children }: MorphPopoverTriggerProps) {
  const ctx = useMorphContext('MorphPopoverTrigger');
  if (!isValidElement(children)) return children;

  const child = children as ReactElement<Record<string, unknown>>;
  const childOnClick = child.props.onClick as ((e: unknown) => void) | undefined;
  const childRef = (child.props as { ref?: Ref<HTMLElement> }).ref;

  return cloneElement(child, {
    id: ctx.triggerId,
    ref: mergeRefs(childRef, ctx.registerTrigger),
    onClick: (e: unknown) => {
      childOnClick?.(e);
      ctx.toggle();
    },
    'aria-haspopup': 'dialog',
    'aria-expanded': ctx.open,
    'aria-controls': ctx.open ? ctx.contentId : undefined,
  });
}

interface MorphPopoverHighlightBounds {
  height: number;
  width: number;
  x: number;
  y: number;
}

interface MorphPopoverHighlightContextValue {
  activate(element: HTMLElement): void;
}

const MorphPopoverHighlightContext = createContext<MorphPopoverHighlightContextValue | null>(null);

export interface MorphPopoverHighlightProps {
  children: ReactNode;
  className?: string;
}

/** Provides one shared background that glides between focused or pointed items. */
export function MorphPopoverHighlight({ children, className }: MorphPopoverHighlightProps) {
  const reduce = useReducedMotion() ?? false;
  const surfaceRef = useRef<HTMLDivElement>(null);
  const [active, setActive] = useState<MorphPopoverHighlightBounds | null>(null);
  const activate = useCallback((element: HTMLElement) => {
    const surface = surfaceRef.current;
    if (!surface || !surface.contains(element)) return;
    const itemRect = element.getBoundingClientRect();
    const surfaceRect = surface.getBoundingClientRect();
    setActive({
      height: itemRect.height,
      width: itemRect.width,
      x: itemRect.left - surfaceRect.left - surface.clientLeft + surface.scrollLeft,
      y: itemRect.top - surfaceRect.top - surface.clientTop + surface.scrollTop,
    });
  }, []);
  const value = useMemo(() => ({ activate }), [activate]);

  return (
    <MorphPopoverHighlightContext.Provider value={value}>
      <div ref={surfaceRef} className={cn('relative isolate', className)}>
        {active ? (
          <motion.span
            aria-hidden="true"
            initial={false}
            animate={{
              height: active.height,
              width: active.width,
              x: active.x,
              y: active.y,
            }}
            transition={reduce ? { duration: 0 } : SPRING_LAYOUT}
            className="pointer-events-none absolute top-0 left-0 z-0 rounded-lg bg-state-hover"
          />
        ) : null}
        {children}
      </div>
    </MorphPopoverHighlightContext.Provider>
  );
}

export interface MorphPopoverHighlightItemProps {
  children: ReactElement;
  /** Positions the highlight on this item when the list first opens. */
  highlighted?: boolean;
}

/** Registers any interactive child with the nearest moving-highlight surface. */
export function MorphPopoverHighlightItem({
  children,
  highlighted = false,
}: MorphPopoverHighlightItemProps) {
  const context = useContext(MorphPopoverHighlightContext);
  const itemRef = useRef<HTMLElement | null>(null);
  const child = children as ReactElement<Record<string, unknown>>;
  const childRef = (child.props as { ref?: Ref<HTMLElement> }).ref;
  const childOnFocus = child.props.onFocus as
    ((event: ReactFocusEvent<HTMLElement>) => void) | undefined;
  const childOnPointerEnter = child.props.onPointerEnter as
    ((event: ReactPointerEvent<HTMLElement>) => void) | undefined;

  useLayoutEffect(() => {
    if (highlighted && itemRef.current) context?.activate(itemRef.current);
  }, [context, highlighted]);

  return cloneElement(child, {
    ref: mergeRefs(childRef, itemRef),
    onFocus: (event: ReactFocusEvent<HTMLElement>) => {
      childOnFocus?.(event);
      if (!event.defaultPrevented) context?.activate(event.currentTarget);
    },
    onPointerEnter: (event: ReactPointerEvent<HTMLElement>) => {
      childOnPointerEnter?.(event);
      if (!event.defaultPrevented) context?.activate(event.currentTarget);
    },
  });
}

const originFor = (side: Side, anchorX: number) =>
  `${anchorX}px ${side === 'bottom' ? 'top' : 'bottom'}`;

// Keep the hidden clip tethered to the measured trigger even after the panel
// flips alignment or shifts away from its preferred edge.
function clipHidden(side: Side, anchorX: number, width: number, height: number, radius: number) {
  const horizontalRadius = Math.min(radius, width / 2);
  const verticalSize = Math.min(radius * 2, height);
  const top = side === 'bottom' ? 0 : Math.max(0, height - verticalSize);
  const bottom = side === 'bottom' ? Math.max(0, height - verticalSize) : 0;
  const right = Math.max(0, width - anchorX - horizontalRadius);
  const left = Math.max(0, anchorX - horizontalRadius);
  return `inset(${top}px ${right}px ${bottom}px ${left}px round ${radius}px)`;
}
const clipShown = (radius: number) => `inset(0% 0% 0% 0% round ${radius}px)`;

// Tween the complex clip-path so it cannot snap when the spring resolves its final distance.
// Entrance and exit deliberately differ — matching Context Menu's cadence — so dismissal reads
// as a quick, deliberate retreat rather than the entrance simply played backwards.
const MORPH_ENTER_TRANSITION = { duration: 0.3, ease: EASE_OUT } as const;
const MORPH_EXIT_TRANSITION = { duration: 0.1, ease: EASE_DISMISS } as const;

export interface MorphPopoverContentProps {
  children: ReactNode;
  side?: Side;
  align?: Align;
  /** Gap between trigger and panel, in px. Default 8. */
  sideOffset?: number;
  /** Panel corner radius, in px. Default 16. */
  radius?: number;
  /** Minimum distance between the panel and collision boundary edges, in px. Default 8. */
  collisionPadding?: number;
  /** Optional element whose visible rect constrains the portalled panel. */
  collisionBoundaryRef?: React.MutableRefObject<HTMLElement | null>;
  /** Keep focus inside the panel while it is open. */
  trapFocus?: boolean;
  className?: string;
}

export function MorphPopoverContent({
  children,
  side = 'bottom',
  align = 'end',
  sideOffset = 8,
  radius = 16,
  collisionPadding = 8,
  collisionBoundaryRef,
  trapFocus = false,
  className,
}: MorphPopoverContentProps) {
  const ctx = useMorphContext('MorphPopoverContent');
  const { window: hostWindow, document: hostDocument, overlayContainer } = useHostEnvironment();
  const reduce = useReducedMotion() ?? false;
  const [portalReady, setPortalReady] = useState(false);
  const restoreFocusRef = useRef<HTMLElement | null>(null);
  const layout = usePopoverPortalPosition(
    ctx.triggerRef,
    ctx.contentRef,
    collisionBoundaryRef,
    portalReady && ctx.open,
  );

  useEffect(() => setPortalReady(true), []);
  useLayoutEffect(() => {
    ctx.trapFocusRef.current = trapFocus;
    return () => {
      ctx.trapFocusRef.current = false;
    };
  }, [ctx.trapFocusRef, trapFocus]);
  const portalRoot = portalReady
    ? (ctx.triggerRef.current?.closest<HTMLElement>('[data-slot="dialog-content"]') ??
      overlayContainer)
    : null;
  const portalRootRect =
    portalRoot && portalRoot !== overlayContainer ? portalRoot.getBoundingClientRect() : null;
  const position = layout
    ? resolvePopoverPosition(layout, {
        side,
        align,
        sideOffset,
        collisionPadding,
        anchorPadding: radius,
      })
    : null;
  const resolvedSide = position?.side ?? side;
  const resolvedAlign = position?.align ?? align;
  const contentWidth = Math.min(layout?.content.width ?? 0, position?.availableWidth ?? 0);
  const contentHeight = Math.min(layout?.content.height ?? 0, position?.availableHeight ?? 0);
  const anchorX = position?.anchorX ?? (align === 'end' ? contentWidth - radius : radius);

  // Exit targets "hidden" directly instead of introducing separate choreography, but each
  // variant carries its own transition — Framer Motion applies whichever variant is being
  // animated *to*, so `animate="show"` uses show's transition and `exit="hidden"` uses hidden's.
  const wrap = reduce
    ? undefined
    : {
        hidden: { opacity: 0, scale: 0.96, transition: MORPH_EXIT_TRANSITION },
        show: { opacity: 1, scale: 1, transition: SPRING_PANEL },
      };
  const clip = reduce
    ? undefined
    : {
        hidden: {
          clipPath: clipHidden(resolvedSide, anchorX, contentWidth, contentHeight, radius),
          transition: MORPH_EXIT_TRANSITION,
        },
        show: {
          clipPath: clipShown(radius),
          transition: MORPH_ENTER_TRANSITION,
        },
      };

  // Keep the server and first client render identical, then mount the portal.
  if (!portalReady) return null;

  // A Radix modal only permits scrolling inside its Content subtree. Portal
  // nested popovers back into that Content and translate viewport coordinates
  // into its transformed containing block; body-level popovers stay fixed.
  return createPortal(
    <AnimatePresence>
      {ctx.open ? (
        <motion.div
          data-morph-popover-portal=""
          data-side={resolvedSide}
          data-align={resolvedAlign}
          // Match the Context Menu elevation on the unclipped wrapper so the
          // shadow continues to hug the morphing surface below.
          variants={wrap}
          initial={reduce ? { opacity: 0 } : 'hidden'}
          animate={reduce ? { opacity: 1 } : 'show'}
          exit={reduce ? { opacity: 0 } : 'hidden'}
          transition={reduce ? { duration: 0.12 } : undefined}
          style={{
            left: (position?.left ?? 0) - (portalRootRect?.left ?? 0),
            top: (position?.top ?? 0) - (portalRootRect?.top ?? 0),
            visibility: layout ? 'visible' : 'hidden',
            transformOrigin: originFor(resolvedSide, anchorX),
          }}
          className={cn(
            'pointer-events-auto z-[9999] drop-shadow-md',
            portalRootRect ? 'absolute' : 'fixed',
          )}
        >
          <FocusScope
            asChild
            loop={trapFocus}
            trapped={trapFocus}
            onMountAutoFocus={(event) => {
              if (!trapFocus) {
                event.preventDefault();
                return;
              }
              restoreFocusRef.current =
                hostDocument.activeElement instanceof hostDocument.defaultView!.HTMLElement
                  ? hostDocument.activeElement
                  : ctx.triggerRef.current;
            }}
            onUnmountAutoFocus={(event) => {
              event.preventDefault();
              if (!trapFocus) return;
              const restore = restoreFocusRef.current ?? ctx.triggerRef.current;
              hostWindow.setTimeout(() => restore?.focus({ preventScroll: true }), 0);
            }}
          >
            <motion.div
              ref={ctx.contentRef}
              id={ctx.contentId}
              role="dialog"
              aria-labelledby={ctx.triggerId}
              variants={clip}
              style={{
                borderRadius: radius,
                maxWidth: position?.availableWidth,
                maxHeight: position?.availableHeight,
              }}
              className={cn('overflow-hidden border border-edge bg-popover', className)}
            >
              {children}
            </motion.div>
          </FocusScope>
        </motion.div>
      ) : null}
    </AnimatePresence>,
    portalRoot ?? overlayContainer,
  );
}
