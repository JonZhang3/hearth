import { useCallback, useLayoutEffect, useRef, useState, type FocusEvent } from 'react';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';

interface WindowInteraction {
  blocked: boolean;
  focused: boolean;
  dismiss: Set<() => void>;
  dispose: () => void;
}

const interactions = new WeakMap<Window, WindowInteraction>();

/** Share native listeners across all hints, while keeping detached windows independent. */
function observeWindow(host: Window): WindowInteraction {
  const existing = interactions.get(host);
  if (existing) return existing;
  const state: WindowInteraction = {
    blocked: false,
    focused: host.document.hasFocus(),
    dismiss: new Set(),
    dispose: () => {},
  };
  const blur = () => {
    state.focused = false;
    state.blocked = true;
    for (const dismiss of state.dismiss) dismiss();
  };
  const focus = () => {
    state.focused = true;
  };
  const interact = () => {
    // Chromium can dispatch pointermove while the native window is inactive.
    // Those events must not authorize the focus restoration that follows.
    if (!state.focused) return;
    state.blocked = false;
  };
  host.addEventListener('blur', blur);
  host.addEventListener('focus', focus);
  // Focus restoration is deliberately not an interaction. Capture real input before React handlers.
  host.document.addEventListener('keydown', interact, true);
  host.document.addEventListener('pointerdown', interact, true);
  host.document.addEventListener('pointermove', interact, true);
  state.dispose = () => {
    host.removeEventListener('blur', blur);
    host.removeEventListener('focus', focus);
    host.document.removeEventListener('keydown', interact, true);
    host.document.removeEventListener('pointerdown', interact, true);
    host.document.removeEventListener('pointermove', interact, true);
    interactions.delete(host);
  };
  interactions.set(host, state);
  return state;
}

/** Prevent Radix from scheduling an open timer for restored focus, including child-button focus. */
export function preventRestoredOverlayFocus(event: FocusEvent<HTMLElement>): void {
  const host = event.currentTarget.ownerDocument.defaultView;
  if (host && interactions.get(host)?.blocked) event.preventDefault();
}

/** Close transient hints on window blur and reject pending opens until fresh user input. */
export function useTransientOverlay({
  open,
  defaultOpen = false,
  onOpenChange,
}: {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
}): { open: boolean; onOpenChange: (open: boolean) => void } {
  const { window: host } = useHostEnvironment();
  const [localOpen, setLocalOpen] = useState(defaultOpen);
  const current = useRef({ open: open ?? localOpen, onOpenChange });
  useLayoutEffect(() => {
    current.current = { open: open ?? localOpen, onOpenChange };
  });
  const changeOpen = useCallback(
    (next: boolean) => {
      if (next && interactions.get(host)?.blocked) return;
      if (current.current.open === next) return;
      // Native blur can arrive before React commits a focus-triggered open.
      current.current.open = next;
      setLocalOpen(next);
      current.current.onOpenChange?.(next);
    },
    [host],
  );
  useLayoutEffect(() => {
    if (!host) return;
    const state = observeWindow(host);
    const dismiss = () => changeOpen(false);
    state.dismiss.add(dismiss);
    if (state.blocked) dismiss();
    return () => {
      state.dismiss.delete(dismiss);
      if (state.dismiss.size === 0) state.dispose();
    };
  }, [host, changeOpen]);
  return { open: open ?? localOpen, onOpenChange: changeOpen };
}
