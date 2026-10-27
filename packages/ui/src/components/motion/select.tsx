'use client';
// beui.dev/components/motion/select

import { ArrowDown01Icon, MinusSignIcon, Tick02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  motion,
  type HTMLMotionProps,
  type Transition,
  useReducedMotion,
  type Variants,
} from 'motion/react';
import {
  createContext,
  type ButtonHTMLAttributes,
  type HTMLAttributes,
  type KeyboardEvent as ReactKeyboardEvent,
  type MutableRefObject,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import { cn } from '@hearth/ui/lib/utils';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { EASE_OUT } from '@hearth/ui/lib/ease';

const INSTANT_TRANSITION: Transition = { duration: 0 };
/** Pill Trigger radii (half the control height) and the concentric card radius of the panel. */
const TRIGGER_RADIUS_PX = { sm: 14, default: 16 } as const;
const SELECT_RADIUS_PX = 14;
/** Trigger edge facing the panel: square while attached, rounding back as the panel detaches. */
type RadiusPhase = 'rest' | 'opening' | 'closing';
const RADIUS_DIP: Record<
  Exclude<RadiusPhase, 'rest'>,
  { keyframes: (radius: number) => number[]; transition: Transition }
> = {
  opening: {
    keyframes: (radius) => [0, 0, radius],
    transition: { duration: 0.6, times: [0, 0.4, 1], ease: EASE_OUT },
  },
  closing: {
    keyframes: (radius) => [radius, 0, radius],
    transition: { duration: 0.42, times: [0, 0.5, 1], ease: EASE_OUT },
  },
};
const CHEVRON_TRANSITION: Transition = { type: 'spring', duration: 0.4, bounce: 0.3 };
const LIST_VARIANTS: Variants = {
  hidden: {},
  show: { transition: { staggerChildren: 0.035, delayChildren: 0.05 } },
};
const ITEM_VARIANTS: Variants = {
  hidden: { opacity: 0, y: -6, filter: 'blur(3px)' },
  show: { opacity: 1, y: 0, filter: 'blur(0px)' },
};

type SelectPlacement = 'bottom' | 'top';

interface SelectContextValue {
  value: string | string[] | undefined;
  multiple: boolean;
  open: boolean;
  setOpen(open: boolean): void;
  select(value: string): void;
  register(value: string, label: ReactNode): void;
  unregister(value: string): void;
  labelFor(value: string | undefined): ReactNode;
  reduce: boolean;
  triggerId: string;
  listId: string;
  disabled: boolean;
  placement: SelectPlacement;
  setPlacement(placement: SelectPlacement): void;
  rootRef: MutableRefObject<HTMLDivElement | null>;
  triggerRef: MutableRefObject<HTMLButtonElement | null>;
  contentRef: MutableRefObject<HTMLDivElement | null>;
  focusIntentRef: MutableRefObject<'first' | 'last' | 'selected'>;
}

const SelectContext = createContext<SelectContextValue | null>(null);

function useSelectContext(component: string) {
  const context = useContext(SelectContext);
  if (!context) throw new Error(`${component} must be used within <Select>`);
  return context;
}

interface SelectBaseProps {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?(open: boolean): void;
  disabled?: boolean;
  className?: string;
  children: ReactNode;
}
/** Multiple selection toggles values without closing the list or moving option focus. */
export type SelectProps = SelectBaseProps &
  (
    | {
        multiple?: false;
        value?: string;
        defaultValue?: string;
        onValueChange?(value: string): void;
      }
    | {
        multiple: true;
        value?: string[];
        defaultValue?: string[];
        onValueChange?(value: string[]): void;
      }
  );

/** Owns selection, disclosure, option labels, and focus recovery for one Select. */
export function Select(props: SelectProps) {
  const { window: hostWindow } = useHostEnvironment();
  const {
    value,
    defaultValue,
    onValueChange,
    multiple = false,
    open: openProp,
    defaultOpen = false,
    onOpenChange,
    disabled = false,
    className,
    children,
  } = props;
  const reduce = useReducedMotion() ?? false;
  const baseId = useId();
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const focusIntentRef = useRef<'first' | 'last' | 'selected'>('selected');
  const [internalOpen, setInternalOpen] = useState(defaultOpen);
  const [internalValue, setInternalValue] = useState(defaultValue);
  const [labels, setLabels] = useState<Map<string, ReactNode>>(new Map());
  const [placement, setPlacement] = useState<SelectPlacement>('bottom');
  const controlled = value !== undefined;
  const openControlled = openProp !== undefined;
  const currentValue = controlled ? value : internalValue;
  const open = openControlled ? openProp : internalOpen;

  const setOpen = useCallback(
    (nextOpen: boolean) => {
      if (!openControlled) setInternalOpen(nextOpen);
      onOpenChange?.(nextOpen);
    },
    [onOpenChange, openControlled],
  );

  const select = useCallback(
    (nextValue: string) => {
      if (props.multiple) {
        const values = Array.isArray(currentValue) ? currentValue : [];
        const next = values.includes(nextValue)
          ? values.filter((value) => value !== nextValue)
          : [...values, nextValue];
        if (!controlled) setInternalValue(next);
        props.onValueChange?.(next);
        return;
      }
      if (!controlled) setInternalValue(nextValue);
      props.onValueChange?.(nextValue);
      setOpen(false);
      hostWindow.requestAnimationFrame(() => triggerRef.current?.focus({ preventScroll: true }));
    },
    [controlled, currentValue, multiple, onValueChange, setOpen, hostWindow],
  );

  const register = useCallback((optionValue: string, label: ReactNode) => {
    setLabels((current) =>
      current.get(optionValue) === label ? current : new Map(current).set(optionValue, label),
    );
  }, []);

  const unregister = useCallback((optionValue: string) => {
    setLabels((current) => {
      if (!current.has(optionValue)) return current;
      const next = new Map(current);
      next.delete(optionValue);
      return next;
    });
  }, []);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    // Intercept before Dialog's document listener so Escape closes only the active list.
    const handleEscape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || !rootRef.current?.contains(event.target as Node)) return;
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
      hostWindow.requestAnimationFrame(() => triggerRef.current?.focus({ preventScroll: true }));
    };
    hostWindow.addEventListener('keydown', handleEscape, true);
    hostWindow.addEventListener('pointerdown', handlePointerDown);
    return () => {
      hostWindow.removeEventListener('pointerdown', handlePointerDown);
      hostWindow.removeEventListener('keydown', handleEscape, true);
    };
  }, [open, setOpen, hostWindow]);

  useEffect(() => {
    if (disabled && open) setOpen(false);
  }, [disabled, open, setOpen]);

  const context = useMemo<SelectContextValue>(
    () => ({
      value: currentValue,
      multiple,
      open,
      setOpen,
      select,
      register,
      unregister,
      labelFor: (optionValue) => (optionValue === undefined ? undefined : labels.get(optionValue)),
      reduce,
      triggerId: `${baseId}-trigger`,
      listId: `${baseId}-list`,
      disabled,
      placement,
      setPlacement,
      rootRef,
      triggerRef,
      contentRef,
      focusIntentRef,
    }),
    [
      baseId,
      currentValue,
      multiple,
      disabled,
      labels,
      open,
      placement,
      reduce,
      register,
      select,
      setOpen,
      unregister,
    ],
  );

  return (
    <SelectContext.Provider value={context}>
      <div ref={rootRef} className={cn('relative w-fit max-w-full', open && 'z-30', className)}>
        {children}
      </div>
    </SelectContext.Provider>
  );
}

export interface SelectValueProps {
  children?: ReactNode;
  placeholder?: ReactNode;
  className?: string;
}

export function SelectValue({ placeholder, className, children }: SelectValueProps) {
  const context = useSelectContext('SelectValue');
  const label =
    children ??
    (Array.isArray(context.value)
      ? context.value.length
        ? context.value.map((value, index) => (
            <span key={value} className="inline-flex items-center gap-1.5">
              {index > 0 && <span aria-hidden="true">,</span>}
              {context.labelFor(value) ?? value}
            </span>
          ))
        : undefined
      : context.labelFor(context.value));
  return (
    <span
      className={cn(
        'inline-flex min-w-0 max-w-full items-center gap-1.5 truncate',
        label !== undefined ? 'text-foreground' : 'text-muted-foreground',
        className,
      )}
    >
      {label ?? placeholder ?? 'Select'}
    </span>
  );
}

export interface SelectTriggerProps extends Omit<HTMLMotionProps<'button'>, 'children'> {
  children: ReactNode;
  size?: 'sm' | 'default';
  /** `ghost` drops the raised field for inline pickers that sit in toolbars and text. */
  variant?: 'default' | 'ghost';
}

/** Keeps the Trigger stationary while animating the edge facing the detached panel. */
export function SelectTrigger({
  children,
  className,
  size = 'default',
  variant = 'default',
  onClick,
  onKeyDown,
  ...props
}: SelectTriggerProps) {
  const context = useSelectContext('SelectTrigger');
  const isTop = context.placement === 'top';
  const triggerRadius = TRIGGER_RADIUS_PX[size];
  // The edge dip plays only after a real toggle. A fresh mount (StrictMode, page switches) starts
  // at rest with a plain radius, so it cannot replay the dip and leave the corners square.
  const [toggle, setToggle] = useState<{ open: boolean; phase: RadiusPhase }>({
    open: context.open,
    phase: 'rest',
  });
  if (toggle.open !== context.open) {
    setToggle({ open: context.open, phase: context.open ? 'opening' : 'closing' });
  }
  const radiusKeyframes =
    toggle.phase === 'rest' ? triggerRadius : RADIUS_DIP[toggle.phase].keyframes(triggerRadius);
  const radiusTransition: Transition =
    context.reduce || toggle.phase === 'rest'
      ? INSTANT_TRANSITION
      : RADIUS_DIP[toggle.phase].transition;

  /** Opens toward the requested keyboard boundary without replacing native button behavior. */
  const handleKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      context.focusIntentRef.current = event.key === 'ArrowUp' ? 'last' : 'first';
      context.setOpen(true);
    }
  };

  return (
    <motion.button
      {...props}
      ref={context.triggerRef}
      type="button"
      id={context.triggerId}
      disabled={context.disabled || props.disabled}
      aria-haspopup="listbox"
      aria-expanded={context.open}
      aria-controls={context.listId}
      initial={false}
      animate={{
        borderTopLeftRadius: isTop ? radiusKeyframes : triggerRadius,
        borderTopRightRadius: isTop ? radiusKeyframes : triggerRadius,
        borderBottomLeftRadius: isTop ? triggerRadius : radiusKeyframes,
        borderBottomRightRadius: isTop ? triggerRadius : radiusKeyframes,
      }}
      transition={{
        borderTopLeftRadius: isTop ? radiusTransition : INSTANT_TRANSITION,
        borderTopRightRadius: isTop ? radiusTransition : INSTANT_TRANSITION,
        borderBottomLeftRadius: isTop ? INSTANT_TRANSITION : radiusTransition,
        borderBottomRightRadius: isTop ? INSTANT_TRANSITION : radiusTransition,
      }}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented) return;
        context.focusIntentRef.current = 'selected';
        context.setOpen(!context.open);
      }}
      onKeyDown={handleKeyDown}
      className={cn(
        'relative z-10 flex w-full items-center justify-between gap-2 rounded-full border border-edge bg-raised text-[length:var(--ui-font-size)] text-foreground shadow-whisper transition-[color,background-color,border-color,box-shadow,outline-color] duration-150 ease-standard',
        size === 'sm' ? 'h-7 pl-3 pr-2' : 'h-8 pl-3.5 pr-2.5',
        'focus-ring hover:border-edge-strong hover:bg-raised-hover aria-expanded:border-edge-strong focus-visible:border-edge-strong disabled:pointer-events-none disabled:opacity-50 disabled:shadow-none aria-invalid:border-destructive aria-invalid:outline-destructive/35 dark:aria-invalid:border-destructive/50',
        variant === 'ghost' &&
          'border-transparent bg-transparent shadow-none hover:border-transparent hover:bg-state-hover aria-expanded:border-transparent aria-expanded:bg-state-selected focus-visible:border-transparent',
        className,
      )}
    >
      {children}
      <motion.span
        aria-hidden="true"
        animate={{ rotate: context.open ? 180 : 0 }}
        transition={context.reduce ? { duration: 0 } : CHEVRON_TRANSITION}
        className="text-muted-foreground"
      >
        <HugeiconsIcon icon={ArrowDown01Icon} className="size-4" />
      </motion.span>
    </motion.button>
  );
}

export interface SelectContentProps extends Omit<HTMLMotionProps<'div'>, 'children'> {
  children: ReactNode;
}

/** Measures and unfolds the locally anchored panel on the roomier vertical side. */
export function SelectContent({
  children,
  className,
  onKeyDown,
  style,
  ...props
}: SelectContentProps) {
  const context = useSelectContext('SelectContent');
  const { window: hostWindow, document: hostDocument } = useHostEnvironment();
  const innerRef = useRef<HTMLUListElement>(null);
  const focusedOpenRef = useRef(false);
  const typeaheadRef = useRef('');
  const typeaheadTimerRef = useRef<number | undefined>(undefined);
  const [height, setHeight] = useState(0);
  const [availableHeight, setAvailableHeight] = useState<number | null>(null);
  const isTop = context.placement === 'top';
  const visibleHeight = availableHeight === null ? height : Math.min(height, availableHeight);
  const nearGap = context.open ? 8 : 0;
  const nearRadius = context.open ? SELECT_RADIUS_PX : 0;
  const gapTransition: Transition = context.open
    ? { type: 'spring', duration: 0.6, bounce: 0.5, delay: 0.12 }
    : { type: 'spring', duration: 0.3, bounce: 0.1 };
  const radiusTransition: Transition = context.open
    ? { duration: 0.3, ease: EASE_OUT, delay: 0.14 }
    : { duration: 0.16, ease: EASE_OUT };

  useLayoutEffect(() => {
    const node = innerRef.current;
    if (!node) return;
    const measure = () => setHeight(node.scrollHeight);
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    if (!context.open) return;
    const trigger = context.triggerRef.current;
    const content = innerRef.current;
    if (!trigger || !content) return;
    const updateLayout = () => {
      const rect = trigger.getBoundingClientRect();
      const layout = resolveSelectLayout(
        rect.top,
        rect.bottom,
        content.scrollHeight,
        hostWindow.innerHeight,
      );
      context.setPlacement(layout.placement);
      setAvailableHeight(layout.availableHeight);
    };
    updateLayout();
    hostWindow.addEventListener('resize', updateLayout);
    hostWindow.addEventListener('scroll', updateLayout, true);
    return () => {
      hostWindow.removeEventListener('resize', updateLayout);
      hostWindow.removeEventListener('scroll', updateLayout, true);
    };
  }, [context.open, context.setPlacement, context.triggerRef, height, hostWindow]);

  useLayoutEffect(() => {
    if (!context.open || focusedOpenRef.current) return;
    const options = enabledOptions(context.contentRef.current);
    if (options.length === 0) return;
    const selectedIndex = options.findIndex(
      (option) => option.getAttribute('aria-selected') === 'true',
    );
    const intent = context.focusIntentRef.current;
    const index =
      intent === 'first' ? 0 : intent === 'last' ? options.length - 1 : Math.max(0, selectedIndex);
    focusedOpenRef.current = true;
    focusSelectOption(options[index]);
  }, [context.contentRef, context.focusIntentRef, context.open]);

  useEffect(() => {
    if (!context.open) focusedOpenRef.current = false;
  }, [context.open]);

  useEffect(
    () => () => {
      if (typeaheadTimerRef.current !== undefined)
        hostWindow.clearTimeout(typeaheadTimerRef.current);
      typeaheadTimerRef.current = undefined;
      typeaheadRef.current = '';
    },
    [hostWindow],
  );

  /** Handles listbox navigation and prefix matching from one delegated listener. */
  const handleKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented) return;
    const options = enabledOptions(context.contentRef.current);
    const currentIndex = options.indexOf(hostDocument.activeElement as HTMLButtonElement);
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      context.setOpen(false);
      hostWindow.requestAnimationFrame(() =>
        context.triggerRef.current?.focus({ preventScroll: true }),
      );
      return;
    }
    if (event.key === 'Tab') {
      context.setOpen(false);
      return;
    }
    const nextIndex = nextSelectIndex(currentIndex, options.length, event.key);
    if (nextIndex !== undefined) {
      event.preventDefault();
      focusSelectOption(options[nextIndex]);
      return;
    }
    if (event.key === ' ' || event.key === 'Enter') return;
    if (event.key.length !== 1 || event.ctrlKey || event.metaKey || event.altKey) return;
    typeaheadRef.current += event.key.toLocaleLowerCase();
    if (typeaheadTimerRef.current !== undefined) hostWindow.clearTimeout(typeaheadTimerRef.current);
    typeaheadTimerRef.current = hostWindow.setTimeout(() => {
      typeaheadRef.current = '';
    }, 500);
    const match = options.find((option) =>
      option.dataset.textValue?.toLocaleLowerCase().startsWith(typeaheadRef.current),
    );
    if (match) {
      event.preventDefault();
      focusSelectOption(match);
    }
  };

  return (
    <motion.div
      {...props}
      ref={context.contentRef}
      id={context.listId}
      role="listbox"
      aria-multiselectable={context.multiple || undefined}
      aria-labelledby={context.triggerId}
      aria-hidden={!context.open}
      inert={!context.open}
      initial={false}
      animate={
        context.reduce
          ? { opacity: context.open ? 1 : 0, height: context.open ? visibleHeight : 0 }
          : {
              opacity: context.open ? 1 : 0,
              height: context.open ? visibleHeight : 0,
              marginTop: isTop ? 0 : nearGap,
              marginBottom: isTop ? nearGap : 0,
              borderTopLeftRadius: isTop ? SELECT_RADIUS_PX : nearRadius,
              borderTopRightRadius: isTop ? SELECT_RADIUS_PX : nearRadius,
              borderBottomLeftRadius: isTop ? nearRadius : SELECT_RADIUS_PX,
              borderBottomRightRadius: isTop ? nearRadius : SELECT_RADIUS_PX,
            }
      }
      transition={
        context.reduce
          ? { duration: 0.12 }
          : {
              opacity: context.open ? { duration: 0.18 } : { duration: 0.16, delay: 0.12 },
              height: context.open
                ? { type: 'spring', duration: 0.42, bounce: 0.14 }
                : { duration: 0.26, ease: EASE_OUT, delay: 0.14 },
              marginTop: isTop ? INSTANT_TRANSITION : gapTransition,
              marginBottom: isTop ? gapTransition : INSTANT_TRANSITION,
              borderTopLeftRadius: isTop ? INSTANT_TRANSITION : radiusTransition,
              borderTopRightRadius: isTop ? INSTANT_TRANSITION : radiusTransition,
              borderBottomLeftRadius: isTop ? radiusTransition : INSTANT_TRANSITION,
              borderBottomRightRadius: isTop ? radiusTransition : INSTANT_TRANSITION,
            }
      }
      onKeyDown={handleKeyDown}
      style={{
        ...style,
        transformOrigin: isTop ? 'bottom' : 'top',
        overflow: 'hidden',
        pointerEvents: context.open ? 'auto' : 'none',
      }}
      className={cn(
        'absolute left-0 z-20 min-w-32 rounded-card border border-edge bg-popover text-[length:var(--ui-font-size)] text-popover-foreground shadow-overlay',
        isTop ? 'bottom-full' : 'top-full',
        className,
      )}
    >
      <motion.ul
        ref={innerRef}
        variants={context.reduce ? undefined : LIST_VARIANTS}
        initial={false}
        animate={context.open ? 'show' : 'hidden'}
        style={{ maxHeight: availableHeight ?? undefined }}
        className="flex flex-col gap-1 overflow-y-auto overscroll-contain p-1"
      >
        {children}
      </motion.ul>
    </motion.div>
  );
}

export interface SelectGroupProps extends HTMLAttributes<HTMLLIElement> {}

export function SelectGroup({ children, className, ...props }: SelectGroupProps) {
  return (
    <li role="presentation" className={cn('list-none', className)} {...props}>
      <ul role="group" className="flex flex-col gap-1">
        {children}
      </ul>
    </li>
  );
}

export interface SelectLabelProps extends HTMLAttributes<HTMLLIElement> {}

export function SelectLabel({ className, ...props }: SelectLabelProps) {
  return (
    <li
      role="presentation"
      className={cn('px-2.5 py-1 text-muted-foreground', className)}
      {...props}
    />
  );
}

export interface SelectItemProps extends Omit<
  ButtonHTMLAttributes<HTMLButtonElement>,
  'value' | 'children' | 'label'
> {
  value: string;
  children: ReactNode;
  label?: ReactNode;
  textValue?: string;
  /** Overrides the visual state for bulk actions; partial selection is announced as unselected. */
  selected?: boolean | 'indeterminate';
}

export function SelectItem({
  value,
  children,
  label,
  textValue,
  className,
  disabled,
  selected: selectedProp,
  onClick,
  ...props
}: SelectItemProps) {
  const context = useSelectContext('SelectItem');
  const selected =
    selectedProp ??
    (Array.isArray(context.value) ? context.value.includes(value) : context.value === value);
  const accessibleText = textValue ?? (typeof children === 'string' ? children : value);
  const selectedLabel = label ?? (typeof children === 'string' ? children : accessibleText);

  useLayoutEffect(() => {
    context.register(value, selectedLabel);
    return () => context.unregister(value);
  }, [context.register, context.unregister, selectedLabel, value]);

  return (
    <motion.li variants={context.reduce ? undefined : ITEM_VARIANTS}>
      <button
        {...props}
        type="button"
        role="option"
        aria-selected={selected === true}
        data-selection-state={
          selected === 'indeterminate' ? 'indeterminate' : selected ? 'selected' : 'unselected'
        }
        data-text-value={accessibleText}
        disabled={disabled || context.disabled}
        onClick={(event) => {
          onClick?.(event);
          if (!event.defaultPrevented) context.select(value);
        }}
        className={cn(
          'flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-1.5 text-left text-[length:var(--ui-font-size)] outline-none transition-colors',
          selected === true
            ? 'bg-state-selected text-foreground hover:bg-state-active focus-visible:bg-state-active'
            : 'text-foreground dark:text-muted-foreground hover:bg-state-hover hover:text-foreground dark:hover:text-foreground focus-visible:bg-state-hover focus-visible:text-foreground dark:focus-visible:text-foreground',
          'disabled:pointer-events-none disabled:opacity-50',
          className,
        )}
      >
        <span className="flex min-w-0 flex-1 items-center gap-1.5">{children}</span>
        {selected ? (
          <HugeiconsIcon
            icon={selected === 'indeterminate' ? MinusSignIcon : Tick02Icon}
            className="size-3.5 shrink-0"
            aria-hidden="true"
          />
        ) : null}
      </button>
    </motion.li>
  );
}

/** Returns the next enabled option index for listbox boundary and arrow keys. */
export function nextSelectIndex(
  currentIndex: number,
  optionCount: number,
  key: string,
): number | undefined {
  if (optionCount <= 0) return undefined;
  if (key === 'Home') return 0;
  if (key === 'End') return optionCount - 1;
  if (key === 'ArrowDown') return currentIndex < 0 ? 0 : (currentIndex + 1) % optionCount;
  if (key === 'ArrowUp')
    return currentIndex < 0 ? optionCount - 1 : (currentIndex - 1 + optionCount) % optionCount;
  return undefined;
}

/** Chooses the upper side only when the panel does not fit below and more room exists above. */
export function resolveSelectPlacement(
  triggerTop: number,
  triggerBottom: number,
  contentHeight: number,
  viewportHeight: number,
): SelectPlacement {
  return resolveSelectLayout(triggerTop, triggerBottom, contentHeight, viewportHeight).placement;
}

/** Resolves placement and scrollable height inside the viewport collision padding. */
export function resolveSelectLayout(
  triggerTop: number,
  triggerBottom: number,
  contentHeight: number,
  viewportHeight: number,
  collisionPadding = 8,
  sideGap = 8,
): { placement: SelectPlacement; availableHeight: number } {
  const above = Math.max(0, triggerTop - collisionPadding - sideGap);
  const below = Math.max(0, viewportHeight - triggerBottom - collisionPadding - sideGap);
  const placement = below < contentHeight && above > below ? 'top' : 'bottom';
  return { placement, availableHeight: placement === 'top' ? above : below };
}

function enabledOptions(content: HTMLElement | null) {
  if (!content) return [];
  return Array.from(content.querySelectorAll<HTMLButtonElement>('[role="option"]:not(:disabled)'));
}

/** Moves DOM focus and keeps the keyboard-active option inside the scroll viewport. */
function focusSelectOption(option: HTMLButtonElement | undefined): void {
  if (!option) return;
  option.focus({ preventScroll: true });
  option.scrollIntoView({ block: 'nearest' });
}
