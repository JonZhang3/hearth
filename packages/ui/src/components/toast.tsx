import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
} from 'react';
import { createPortal } from 'react-dom';
import { AnimatePresence, motion, useIsPresent } from 'motion/react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  CheckmarkCircle02Icon,
  InformationCircleIcon,
  Alert02Icon,
  MultiplicationSignCircleIcon,
  Cancel01Icon,
} from '@hugeicons/core-free-icons';
import { activeHostDocument, subscribeActiveHost } from '@hearth/ui/lib/host-environment';
import { EASE_OUT, MOTION_MS } from '@hearth/ui/lib/ease';
import { toast, toastStore, type ToastRecord } from '@hearth/ui/lib/toast-store';
import { Button } from '@hearth/ui/components/button';

export { toast };
export type { ToastOptions, ToastId, ToastType } from '@hearth/ui/lib/toast-store';

/** Accessible labels supplied by the application's localization layer. */
export interface ToasterProps {
  label?: string;
  closeLabel?: string;
}

const icons = {
  default: InformationCircleIcon,
  success: CheckmarkCircle02Icon,
  error: MultiplicationSignCircleIcon,
  warning: Alert02Icon,
  info: InformationCircleIcon,
};

/** Exiting copies are visual only; the live region announces the latest record separately. */
function ToastMessage({ record, reduced }: { record: ToastRecord; reduced: boolean }) {
  const present = useIsPresent();
  return (
    <motion.div
      data-toast-current={present}
      aria-hidden={!present}
      inert={!present}
      style={present ? undefined : { position: 'absolute', inset: 0, pointerEvents: 'none' }}
      initial={reduced ? false : { opacity: 0, y: 4, filter: 'blur(2px)' }}
      animate={{ opacity: 1, y: 0, filter: 'blur(0px)' }}
      exit={{ opacity: 0, y: reduced ? 0 : -4, filter: reduced ? 'blur(0px)' : 'blur(2px)' }}
      transition={{ duration: reduced ? 0 : MOTION_MS.base / 1000, ease: EASE_OUT }}
    >
      <div data-toast-title="" className="hearth-toast-title font-medium">
        {record.title}
      </div>
      {record.description ? (
        <div className="hearth-toast-description mt-1 whitespace-pre-wrap">
          {record.description}
        </div>
      ) : null}
    </motion.div>
  );
}

function ToastCard({
  record,
  index,
  offset,
  expanded,
  reduced,
  closeLabel,
  onSize,
  frontSize,
}: {
  record: ToastRecord;
  index: number;
  offset: number;
  expanded: boolean;
  reduced: boolean;
  closeLabel: string;
  onSize: (id: ToastRecord['id'], size: { width: number; height: number }) => void;
  frontSize?: { width: number; height: number };
}) {
  const ref = useRef<HTMLLIElement>(null);
  const present = useIsPresent();
  const [multiline, setMultiline] = useState(false);
  useLayoutEffect(() => {
    const element = ref.current;
    if (!element) return;
    const measure = () => {
      onSize(record.id, { width: element.offsetWidth, height: element.offsetHeight });
      const title = element.querySelector<HTMLElement>(
        '[data-toast-current="true"] [data-toast-title]',
      );
      if (title)
        setMultiline(
          title.offsetHeight >
            parseFloat(element.ownerDocument.defaultView!.getComputedStyle(title).lineHeight) * 1.5,
        );
    };
    measure();
    const host = element.ownerDocument.defaultView as Window & typeof globalThis;
    const observer = new host.ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, [record.id, record.revision, onSize]);

  const hidden = index > 0 && !expanded;
  const duration = record.duration ?? 4000;
  const quietClose =
    record.type === 'success' &&
    !record.description &&
    !record.action &&
    !multiline &&
    Number.isFinite(duration) &&
    duration > 0;
  return (
    <motion.li
      ref={ref}
      layout={reduced ? false : 'size'}
      data-toast=""
      data-exiting={!present}
      data-type={record.type}
      data-toast-id={record.id}
      data-detailed={!!record.description || multiline}
      data-quiet-close={quietClose}
      className="hearth-toast rounded-lg shadow-overlay"
      style={{
        zIndex: 3 - index,
        pointerEvents: hidden ? 'none' : 'auto',
        width: hidden ? frontSize?.width : undefined,
        height: hidden ? frontSize?.height : undefined,
        overflow: hidden ? 'hidden' : undefined,
      }}
      inert={hidden}
      initial={{ opacity: 0, y: reduced ? 0 : -6, scale: reduced ? 1 : 0.98 }}
      animate={{ opacity: 1, y: offset, scale: reduced || expanded ? 1 : 1 - index * 0.04 }}
      exit={{
        opacity: 0,
        y: reduced ? offset : offset - 4,
        transition: { duration: reduced ? 0 : MOTION_MS.fast / 1000 },
      }}
      transition={{
        duration: reduced ? 0 : MOTION_MS.slow / 1000,
        ease: EASE_OUT,
        opacity: { duration: reduced ? 0 : MOTION_MS.slow / 1000 },
      }}
      onKeyDown={(event) => {
        if (event.key !== 'Escape') return;
        event.preventDefault();
        event.stopPropagation();
        toast.dismiss(record.id);
      }}
    >
      <motion.div
        layout={reduced ? false : 'position'}
        className="hearth-toast-content"
        style={{ visibility: hidden ? 'hidden' : undefined }}
      >
        <span className="hearth-toast-icon grid size-4 shrink-0" aria-hidden="true">
          <AnimatePresence initial={false}>
            <motion.span
              key={record.type}
              className="col-start-1 row-start-1"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={{ duration: reduced ? 0 : MOTION_MS.base / 1000 }}
            >
              <HugeiconsIcon icon={icons[record.type]} className="size-4" />
            </motion.span>
          </AnimatePresence>
        </span>
        <div className="hearth-toast-message relative min-w-0 flex-1" data-toast-message="">
          <AnimatePresence initial={false}>
            <ToastMessage key={record.revision} record={record} reduced={reduced} />
          </AnimatePresence>
        </div>
        {record.action ? (
          <Button
            type="button"
            variant="secondary"
            size="sm"
            className="hearth-toast-action h-auto min-h-7 whitespace-normal"
            onClick={() => {
              try {
                record.action!.onClick();
              } finally {
                toast.dismiss(record.id);
              }
            }}
          >
            {record.action.label}
          </Button>
        ) : null}
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="hearth-toast-close text-muted-foreground"
          aria-label={closeLabel}
          aria-keyshortcuts="Escape"
          onClick={() => toast.dismiss(record.id)}
        >
          <HugeiconsIcon icon={Cancel01Icon} aria-hidden="true" />
        </Button>
      </motion.div>
    </motion.li>
  );
}

function ToastViewport({
  document,
  label,
  closeLabel,
}: Required<ToasterProps> & { document: Document }) {
  const records = useSyncExternalStore(
    toastStore.subscribe,
    toastStore.getSnapshot,
    toastStore.getSnapshot,
  );
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const stackRef = useRef<HTMLOListElement>(null);
  const previousFocus = useRef<HTMLElement | null>(null);
  const [exitRevision, setExitRevision] = useState(0);
  const [sizes, setSizes] = useState(
    new Map<ToastRecord['id'], { width: number; height: number }>(),
  );
  const expanded = hovered || focused;
  const media = document.defaultView!.matchMedia('(prefers-reduced-motion: reduce)');
  const subscribeMotion = useCallback(
    (listener: () => void) => {
      const query = document.defaultView!.matchMedia('(prefers-reduced-motion: reduce)');
      query.addEventListener('change', listener);
      return () => query.removeEventListener('change', listener);
    },
    [document],
  );
  const reduced = useSyncExternalStore(
    subscribeMotion,
    () => media.matches,
    () => true,
  );
  const onSize = useCallback((id: ToastRecord['id'], size: { width: number; height: number }) => {
    setSizes((current) =>
      current.get(id)?.height === size.height && current.get(id)?.width === size.width
        ? current
        : new Map(current).set(id, size),
    );
  }, []);
  useEffect(() => {
    toastStore.setPaused(expanded);
    return () => toastStore.setPaused(false);
  }, [expanded]);
  useEffect(() => {
    const ids = new Set(records.map((record) => record.id));
    setSizes((current) =>
      [...current.keys()].some((id) => !ids.has(id))
        ? new Map([...current].filter(([id]) => ids.has(id)))
        : current,
    );
    if (!records.length) {
      setHovered(false);
    }
  }, [records]);
  useEffect(() => {
    // Removing the focused card does not reliably dispatch blur across Chromium documents.
    if (!focused || stackRef.current?.contains(document.activeElement)) return;
    if (document.activeElement === document.body) {
      const next = stackRef.current?.querySelector<HTMLButtonElement>(
        '[data-toast]:not([data-exiting="true"]) button',
      );
      if (next) {
        next.focus({ preventScroll: true });
        return;
      }
    }
    if (document.activeElement === document.body && previousFocus.current?.isConnected) {
      previousFocus.current.focus({ preventScroll: true });
    }
    previousFocus.current = null;
    setFocused(false);
  }, [records, document, focused, exitRevision]);
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (
        !event.altKey ||
        event.code !== 'KeyT' ||
        event.ctrlKey ||
        event.metaKey ||
        event.shiftKey ||
        event.repeat
      )
        return;
      const target = stackRef.current?.querySelector<HTMLButtonElement>(
        '[data-toast]:not([data-exiting="true"]) button',
      );
      if (!target) return;
      event.preventDefault();
      event.stopPropagation();
      if (!stackRef.current?.contains(document.activeElement)) {
        previousFocus.current = document.activeElement as HTMLElement | null;
      }
      setFocused(true);
      target.focus({ preventScroll: true });
    };
    // Capture before editor and terminal handlers consume the shortcut, in the presenting document only.
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [document]);
  let offset = 0;
  const visible = records.slice(0, 3);
  return (
    <section
      data-hearth-toaster=""
      data-expanded={expanded}
      className="hearth-toaster"
      style={{ '--toast-visible-count': visible.length || 1 } as CSSProperties}
      aria-label={label}
      aria-keyshortcuts="Alt+T"
    >
      {/* Live content stays outside the inert, visually collapsed cards and includes queued messages. */}
      {(['polite', 'assertive'] as const).map((priority) => (
        <div
          key={priority}
          className="sr-only"
          role={priority === 'assertive' ? 'alert' : 'status'}
          aria-live={priority}
          aria-relevant="additions text"
          aria-atomic="false"
        >
          {records
            .filter((record) => (record.type === 'error') === (priority === 'assertive'))
            .map((record) => (
              <div key={record.id} data-toast-announcement={record.id} aria-atomic="true">
                {record.title}
                {record.description ? <span> {record.description}</span> : null}
              </div>
            ))}
        </div>
      ))}
      <ol
        ref={stackRef}
        className="hearth-toast-stack"
        style={{
          height: expanded
            ? visible.reduce((sum, record) => sum + (sizes.get(record.id)?.height ?? 48) + 8, 0)
            : visible.length
              ? (sizes.get(visible[0]!.id)?.height ?? 48) + (visible.length - 1) * 8
              : 0,
        }}
        onPointerEnter={() => setHovered(true)}
        onPointerLeave={() => setHovered(false)}
        onFocusCapture={(event) => {
          if (
            !focused &&
            !event.currentTarget.contains(event.relatedTarget as Node | null) &&
            event.relatedTarget
          ) {
            previousFocus.current = event.relatedTarget as HTMLElement;
          }
          setFocused(true);
        }}
        onBlurCapture={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false);
        }}
      >
        <AnimatePresence onExitComplete={() => setExitRevision((revision) => revision + 1)}>
          {visible.map((record, index) => {
            const y = expanded ? offset : index * 8;
            offset += (sizes.get(record.id)?.height ?? 48) + 8;
            return (
              <ToastCard
                key={record.id}
                record={record}
                index={index}
                offset={y}
                expanded={expanded}
                reduced={reduced}
                closeLabel={closeLabel}
                onSize={onSize}
                frontSize={sizes.get(visible[0]!.id)}
              />
            );
          })}
        </AnimatePresence>
      </ol>
    </section>
  );
}

/** A single application-wide notification host that follows the active presentation window. */
export function Toaster({
  label = 'Notifications',
  closeLabel = 'Dismiss notification',
}: ToasterProps) {
  const document = useSyncExternalStore(subscribeActiveHost, activeHostDocument, () => undefined);
  useEffect(() => toastStore.attach(), []);
  return document?.body
    ? createPortal(
        <ToastViewport document={document} label={label} closeLabel={closeLabel} />,
        document.body,
      )
    : null;
}
