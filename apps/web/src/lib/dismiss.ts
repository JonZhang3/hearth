import { type RefObject, useEffect } from "react";

/**
 * useDismiss closes an open menu on Escape, when the focus leaves it, and on any
 * click, including one on its own entries. The toggle handles its clicks itself.
 */
export function useDismiss(
  open: boolean,
  close: () => void,
  root: RefObject<HTMLElement | null>,
  toggle: RefObject<HTMLElement | null>,
) {
  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const { signal } = controller;
    const closeOnClick = (event: Event) => {
      if (!toggle.current?.contains(event.target as Node)) close();
    };
    const closeOnFocus = (event: Event) => {
      if (!root.current?.contains(event.target as Node)) close();
    };
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      close();
      toggle.current?.focus();
    };
    document.addEventListener("click", closeOnClick, { signal });
    document.addEventListener("focusin", closeOnFocus, { signal });
    document.addEventListener("keydown", closeOnEscape, { signal });
    return () => controller.abort();
  }, [open]);
}
