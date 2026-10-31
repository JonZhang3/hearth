import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import * as React from 'react';
import * as ContextMenuPrimitive from '@radix-ui/react-context-menu';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';

import { cn } from '@hearth/ui/lib/utils';
import { EASE_DISMISS, EASE_OUT, SPRING_LAYOUT, SPRING_PANEL } from '@hearth/ui/lib/ease';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon, Tick02Icon } from '@hugeicons/core-free-icons';

interface ContextMenuMotionContextValue {
  active: ContextMenuHighlightBounds | null;
  activate: (element: HTMLElement, variant: 'default' | 'destructive') => void;
  reducedMotion: boolean;
}

interface ContextMenuHighlightBounds {
  height: number;
  variant: 'default' | 'destructive';
  width: number;
  x: number;
  y: number;
}

type ContextMenuOpenModality = 'keyboard' | 'pointer' | 'touch';

/** Retains the beUI Animated Context Menu entrance cadence. */
const CONTEXT_MENU_ENTER_DURATION = 0.3;
/** Makes dismissal responsive while preserving the complete reverse morph. */
const CONTEXT_MENU_EXIT_DURATION = 0.1;
/** Reverses EASE_OUT so dismissal remains visible while retracing the entrance. */
const CONTEXT_MENU_EXIT_EASE = EASE_DISMISS;
/** Keeps the expanded surface radius stable while clip-path interpolates. */
const CONTEXT_MENU_SHOWN_CLIP = 'inset(0px 0px 0px 0px round 14px)';

interface ContextMenuRootMotionContextValue {
  invocation: number;
  modality: ContextMenuOpenModality;
  open: boolean;
  point: { x: number; y: number };
  recordOrigin: (point: { x: number; y: number }, modality: ContextMenuOpenModality) => void;
}

const ContextMenuMotionContext = React.createContext<ContextMenuMotionContextValue | null>(null);
const ContextMenuRootMotionContext = React.createContext<ContextMenuRootMotionContextValue | null>(
  null,
);

/** Assigns a DOM node to the consumer ref while retaining an internal measurement ref. */
function assignRef<T>(ref: React.Ref<T> | undefined, value: T | null) {
  if (typeof ref === 'function') ref(value);
  else if (ref) ref.current = value;
}

/** Clamps a value to the measured menu bounds. */
function clamp(value: number, minimum: number, maximum: number) {
  return Math.min(Math.max(value, minimum), maximum);
}

/** Collapses the menu to a small rounded rectangle around the invocation point. */
function collapsedClip(origin: { x: number; y: number }, size: { height: number; width: number }) {
  const half = 8;
  const top = clamp(origin.y - half, 0, size.height);
  const right = clamp(size.width - origin.x - half, 0, size.width);
  const bottom = clamp(size.height - origin.y - half, 0, size.height);
  const left = clamp(origin.x - half, 0, size.width);
  return `inset(${top}px ${right}px ${bottom}px ${left}px round 10px)`;
}

/** Provides the clipped visual surface and a highlight that paints below menu content. */
function ContextMenuMotionSurface({
  children,
  className,
  collapsedClip,
  modality = 'pointer',
  morphOpen,
}: React.PropsWithChildren<{
  className?: string;
  collapsedClip?: string;
  modality?: ContextMenuOpenModality;
  morphOpen?: boolean;
}>) {
  const [active, setActive] = React.useState<ContextMenuHighlightBounds | null>(null);
  const reducedMotion = Boolean(useReducedMotion());
  const morphEnabled = collapsedClip !== undefined && morphOpen !== undefined;
  const activate = React.useCallback((element: HTMLElement, variant: 'default' | 'destructive') => {
    const surface = element.closest<HTMLElement>('[data-slot="context-menu-motion-surface"]');
    if (!surface) return;

    const itemRect = element.getBoundingClientRect();
    const surfaceRect = surface.getBoundingClientRect();
    setActive({
      height: itemRect.height,
      variant,
      width: itemRect.width,
      x: itemRect.left - surfaceRect.left - surface.clientLeft + surface.scrollLeft,
      y: itemRect.top - surfaceRect.top - surface.clientTop + surface.scrollTop,
    });
  }, []);
  const value = React.useMemo(
    () => ({ active, activate, reducedMotion }),
    [active, activate, reducedMotion],
  );

  return (
    <motion.div
      data-slot="context-menu-motion-surface"
      initial={false}
      animate={
        morphEnabled
          ? {
              clipPath:
                reducedMotion || modality === 'keyboard' || morphOpen
                  ? CONTEXT_MENU_SHOWN_CLIP
                  : collapsedClip,
            }
          : undefined
      }
      transition={
        morphEnabled
          ? reducedMotion || modality === 'keyboard'
            ? { duration: 0 }
            : {
                duration: morphOpen ? CONTEXT_MENU_ENTER_DURATION : CONTEXT_MENU_EXIT_DURATION,
                ease: morphOpen ? EASE_OUT : CONTEXT_MENU_EXIT_EASE,
              }
          : undefined
      }
      className={cn(
        'context-menu-motion-surface relative isolate w-full rounded-card border border-edge bg-popover',
        className,
      )}
    >
      <ContextMenuMotionContext.Provider value={value}>
        {active ? (
          <motion.span
            aria-hidden="true"
            initial={false}
            animate={{ x: active.x, y: active.y }}
            className={cn(
              'pointer-events-none absolute top-0 left-0 z-0 rounded-lg',
              active.variant === 'destructive' ? 'bg-destructive/10' : 'bg-state-hover',
            )}
            style={{ height: active.height, width: active.width }}
            transition={reducedMotion ? { duration: 0 } : SPRING_LAYOUT}
          />
        ) : null}
        {children}
      </ContextMenuMotionContext.Provider>
    </motion.div>
  );
}

/** Maps Radix-managed focus to the surface-level animated highlight. */
function useContextMenuHighlight(variant: 'default' | 'destructive' = 'default') {
  const context = React.useContext(ContextMenuMotionContext);

  return {
    onFocus: (element: HTMLElement) => context?.activate(element, variant),
    reducedMotion: context?.reducedMotion ?? false,
  };
}

const contextMenuPositionerClasses =
  'context-menu-motion-positioner relative z-50 rounded-card text-popover-foreground drop-shadow-md outline-none';

function ContextMenu({
  children,
  onOpenChange,
  open: controlledOpen,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Root>) {
  const [motionState, setMotionState] = React.useState<
    Omit<ContextMenuRootMotionContextValue, 'recordOrigin'>
  >({
    invocation: 0,
    modality: 'pointer',
    open: false,
    point: { x: 0, y: 0 },
  });
  const recordOrigin = React.useCallback(
    (point: { x: number; y: number }, modality: ContextMenuOpenModality) => {
      setMotionState((current) => ({
        ...current,
        invocation: current.invocation + 1,
        modality,
        point,
      }));
    },
    [],
  );
  const value = React.useMemo(
    // Controlled changes need not invoke onOpenChange; animation must follow the rendered state.
    () => ({ ...motionState, open: controlledOpen ?? motionState.open, recordOrigin }),
    [controlledOpen, motionState, recordOrigin],
  );

  return (
    <ContextMenuRootMotionContext.Provider value={value}>
      <ContextMenuPrimitive.Root
        data-slot="context-menu"
        open={controlledOpen}
        onOpenChange={(open) => {
          setMotionState((current) => ({ ...current, open }));
          onOpenChange?.(open);
        }}
        {...props}
      >
        {children}
      </ContextMenuPrimitive.Root>
    </ContextMenuRootMotionContext.Provider>
  );
}

function ContextMenuTrigger({
  className,
  onContextMenu,
  onKeyDown,
  onPointerDown,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Trigger>) {
  const motionContext = React.useContext(ContextMenuRootMotionContext);
  const keyboardOpeningRef = React.useRef(false);

  return (
    <ContextMenuPrimitive.Trigger
      data-slot="context-menu-trigger"
      className={cn('select-none', className)}
      onContextMenu={(event) => {
        onContextMenu?.(event);
        if (!event.defaultPrevented && !keyboardOpeningRef.current) {
          motionContext?.recordOrigin({ x: event.clientX, y: event.clientY }, 'pointer');
        }
      }}
      onKeyDown={(event) => {
        onKeyDown?.(event);
        if (event.defaultPrevented) return;
        if (event.key !== 'ContextMenu' && !(event.shiftKey && event.key === 'F10')) return;

        event.preventDefault();
        const rect = event.currentTarget.getBoundingClientRect();
        const point = {
          x: rect.left + Math.min(24, rect.width / 2),
          y: rect.top + rect.height / 2,
        };
        motionContext?.recordOrigin(point, 'keyboard');
        keyboardOpeningRef.current = true;
        event.currentTarget.dispatchEvent(
          new MouseEvent('contextmenu', {
            bubbles: true,
            cancelable: true,
            clientX: point.x,
            clientY: point.y,
          }),
        );
        keyboardOpeningRef.current = false;
      }}
      onPointerDown={(event) => {
        onPointerDown?.(event);
        if (
          !event.defaultPrevented &&
          (event.pointerType === 'touch' || event.pointerType === 'pen')
        ) {
          motionContext?.recordOrigin({ x: event.clientX, y: event.clientY }, 'touch');
        }
      }}
      {...props}
    />
  );
}

function ContextMenuGroup({
  className,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Group>) {
  return (
    <ContextMenuPrimitive.Group
      data-slot="context-menu-group"
      className={cn('relative z-10', className)}
      {...props}
    />
  );
}

function ContextMenuPortal({ ...props }: React.ComponentProps<typeof ContextMenuPrimitive.Portal>) {
  return (
    <ContextMenuPrimitive.Portal
      container={useHostEnvironment().overlayContainer}
      data-slot="context-menu-portal"
      {...props}
    />
  );
}

function ContextMenuSub({ ...props }: React.ComponentProps<typeof ContextMenuPrimitive.Sub>) {
  return <ContextMenuPrimitive.Sub data-slot="context-menu-sub" {...props} />;
}

function ContextMenuRadioGroup({
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.RadioGroup>) {
  return <ContextMenuPrimitive.RadioGroup data-slot="context-menu-radio-group" {...props} />;
}

function ContextMenuContent({
  className,
  children,
  ref,
  style,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Content>) {
  const motionContext = React.useContext(ContextMenuRootMotionContext);
  const [contentNode, setContentNode] = React.useState<HTMLDivElement | null>(null);
  const [clipHidden, setClipHidden] = React.useState('inset(45% 45% 45% 45% round 10px)');
  const [morphReady, setMorphReady] = React.useState(false);
  const setContentRef = React.useCallback(
    (node: HTMLDivElement | null) => {
      setContentNode(node);
      assignRef(ref, node);
    },
    [ref],
  );

  React.useLayoutEffect(() => {
    if (!motionContext?.open) {
      setMorphReady(false);
      return;
    }

    let openFrame = 0;
    const prepareFrame = requestAnimationFrame(() => {
      const content = contentNode;
      if (!content) return;

      // Radix positions the floating element after its initial off-screen measurement.
      const rect = content.getBoundingClientRect();
      setClipHidden(
        collapsedClip(
          {
            x: clamp(motionContext.point.x - rect.left, 12, Math.max(12, rect.width - 12)),
            y: clamp(motionContext.point.y - rect.top, 12, Math.max(12, rect.height - 12)),
          },
          { height: rect.height, width: rect.width },
        ),
      );
      setMorphReady(false);

      if (motionContext.modality === 'keyboard') {
        setMorphReady(true);
        return;
      }

      openFrame = requestAnimationFrame(() => setMorphReady(true));
    });
    return () => {
      cancelAnimationFrame(prepareFrame);
      cancelAnimationFrame(openFrame);
    };
  }, [
    contentNode,
    motionContext?.invocation,
    motionContext?.modality,
    motionContext?.open,
    motionContext?.point.x,
    motionContext?.point.y,
  ]);

  return (
    <ContextMenuPrimitive.Portal container={useHostEnvironment().overlayContainer}>
      <ContextMenuPrimitive.Content
        ref={setContentRef}
        data-slot="context-menu-content"
        data-context-menu-modality={motionContext?.modality ?? 'pointer'}
        data-morph-ready={morphReady ? 'true' : 'false'}
        collisionPadding={8}
        className={cn(
          'max-h-(--radix-context-menu-content-available-height) min-w-56',
          contextMenuPositionerClasses,
          className,
        )}
        style={style}
        {...props}
      >
        <ContextMenuMotionSurface
          className="max-h-(--radix-context-menu-content-available-height) overflow-x-hidden overflow-y-auto p-1.5"
          collapsedClip={clipHidden}
          modality={motionContext?.modality}
          morphOpen={Boolean(motionContext?.open && morphReady)}
        >
          {children}
        </ContextMenuMotionSurface>
      </ContextMenuPrimitive.Content>
    </ContextMenuPrimitive.Portal>
  );
}

function ContextMenuItem({
  className,
  children,
  inset,
  variant = 'default',
  onFocus,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Item> & {
  inset?: boolean;
  variant?: 'default' | 'destructive';
}) {
  const motionHighlight = useContextMenuHighlight(variant);

  return (
    <ContextMenuPrimitive.Item
      data-slot="context-menu-item"
      data-inset={inset}
      data-variant={variant}
      className={cn(
        "ui-font-compact group/context-menu-item relative z-10 flex items-center gap-2.5 rounded-lg px-2.5 py-2 outline-hidden select-none data-inset:pl-8 data-[variant=destructive]:text-destructive data-disabled:pointer-events-none data-disabled:opacity-40 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4 data-[variant=destructive]:*:[svg]:text-destructive",
        className,
      )}
      onFocus={(event) => {
        onFocus?.(event);
        if (!event.defaultPrevented) motionHighlight.onFocus(event.currentTarget);
      }}
      {...props}
    >
      {children}
    </ContextMenuPrimitive.Item>
  );
}

function ContextMenuSubTrigger({
  className,
  inset,
  children,
  onFocus,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.SubTrigger> & {
  inset?: boolean;
}) {
  const motionHighlight = useContextMenuHighlight();

  return (
    <ContextMenuPrimitive.SubTrigger
      data-slot="context-menu-sub-trigger"
      data-inset={inset}
      className={cn(
        "ui-font-compact relative z-10 flex items-center gap-2.5 rounded-lg px-2.5 py-2 outline-hidden select-none data-inset:pl-8 data-disabled:pointer-events-none data-disabled:opacity-40 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      onFocus={(event) => {
        onFocus?.(event);
        if (!event.defaultPrevented) motionHighlight.onFocus(event.currentTarget);
      }}
      {...props}
    >
      {children}
      <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} className="ml-auto" />
    </ContextMenuPrimitive.SubTrigger>
  );
}

function ContextMenuSubContent({
  className,
  children,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.SubContent>) {
  return (
    <ContextMenuPrimitive.SubContent
      data-slot="context-menu-sub-content"
      data-context-menu-modality="pointer"
      data-morph-ready="true"
      collisionPadding={8}
      className={cn('min-w-56', contextMenuPositionerClasses, className)}
      {...props}
    >
      <ContextMenuMotionSurface className="overflow-hidden p-1.5">
        {children}
      </ContextMenuMotionSurface>
    </ContextMenuPrimitive.SubContent>
  );
}

function ContextMenuCheckboxItem({
  className,
  children,
  checked,
  inset,
  onFocus,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.CheckboxItem> & {
  inset?: boolean;
}) {
  const motionHighlight = useContextMenuHighlight();

  return (
    <ContextMenuPrimitive.CheckboxItem
      data-slot="context-menu-checkbox-item"
      data-inset={inset}
      className={cn(
        "ui-font-compact relative z-10 flex items-center gap-2.5 rounded-lg py-2 pr-8 pl-2.5 outline-hidden select-none data-inset:pl-8 data-disabled:pointer-events-none data-disabled:opacity-40 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      checked={checked}
      onFocus={(event) => {
        onFocus?.(event);
        if (!event.defaultPrevented) motionHighlight.onFocus(event.currentTarget);
      }}
      {...props}
    >
      <span className="pointer-events-none absolute right-2">
        <AnimatePresence initial={false}>
          {checked ? (
            <motion.span
              key="check"
              initial={motionHighlight.reducedMotion ? false : { opacity: 0, scale: 0.75 }}
              animate={{ opacity: 1, scale: 1 }}
              exit={{ opacity: 0, scale: motionHighlight.reducedMotion ? 1 : 0.75 }}
              transition={motionHighlight.reducedMotion ? { duration: 0.08 } : SPRING_PANEL}
            >
              <HugeiconsIcon icon={Tick02Icon} strokeWidth={2} />
            </motion.span>
          ) : null}
        </AnimatePresence>
      </span>
      {children}
    </ContextMenuPrimitive.CheckboxItem>
  );
}

function ContextMenuRadioItem({
  className,
  children,
  inset,
  onFocus,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.RadioItem> & {
  inset?: boolean;
}) {
  const motionHighlight = useContextMenuHighlight();

  return (
    <ContextMenuPrimitive.RadioItem
      data-slot="context-menu-radio-item"
      data-inset={inset}
      className={cn(
        "ui-font-compact group/context-menu-radio-item relative z-10 flex items-center gap-2.5 rounded-lg py-2 pr-8 pl-2.5 outline-hidden select-none data-inset:pl-8 data-disabled:pointer-events-none data-disabled:opacity-40 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      onFocus={(event) => {
        onFocus?.(event);
        if (!event.defaultPrevented) motionHighlight.onFocus(event.currentTarget);
      }}
      {...props}
    >
      <span className="pointer-events-none absolute right-2">
        <ContextMenuPrimitive.ItemIndicator
          forceMount
          className="opacity-0 transition-opacity duration-100 group-data-[state=checked]/context-menu-radio-item:opacity-100 motion-reduce:transition-none"
        >
          <HugeiconsIcon icon={Tick02Icon} strokeWidth={2} />
        </ContextMenuPrimitive.ItemIndicator>
      </span>
      {children}
    </ContextMenuPrimitive.RadioItem>
  );
}

function ContextMenuLabel({
  className,
  inset,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Label> & {
  inset?: boolean;
}) {
  return (
    <ContextMenuPrimitive.Label
      data-slot="context-menu-label"
      data-inset={inset}
      className={cn(
        'ui-font-micro relative z-10 px-2.5 pt-1.5 pb-1 font-semibold tracking-[0.12em] text-muted-foreground uppercase data-inset:pl-8',
        className,
      )}
      {...props}
    />
  );
}

function ContextMenuSeparator({
  className,
  ...props
}: React.ComponentProps<typeof ContextMenuPrimitive.Separator>) {
  return (
    <ContextMenuPrimitive.Separator
      data-slot="context-menu-separator"
      className={cn('relative z-10 -mx-1 my-1 h-px bg-edge', className)}
      {...props}
    />
  );
}

function ContextMenuShortcut({ className, ...props }: React.ComponentProps<'span'>) {
  return (
    <span
      data-slot="context-menu-shortcut"
      className={cn(
        'ui-font-micro ml-auto pl-4 font-medium tracking-wide text-muted-foreground',
        className,
      )}
      {...props}
    />
  );
}

export {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuCheckboxItem,
  ContextMenuRadioItem,
  ContextMenuLabel,
  ContextMenuSeparator,
  ContextMenuShortcut,
  ContextMenuGroup,
  ContextMenuPortal,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuRadioGroup,
};
