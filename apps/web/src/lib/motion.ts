import { useSyncExternalStore } from "react";

export const reducedMotion = "(prefers-reduced-motion: reduce)";
/** Below this width the columns stack and the steps no longer follow the scroll position. */
export const narrowScreen = "(max-width: 760px)";

/** useReducedMotion tells whether the visitor asked for less motion. The server assumes not. */
export function useReducedMotion() {
  return useSyncExternalStore(
    (notify) => {
      const query = matchMedia(reducedMotion);
      query.addEventListener("change", notify);
      return () => query.removeEventListener("change", notify);
    },
    () => matchMedia(reducedMotion).matches,
    () => false,
  );
}

/** reveal fades a changed piece of an illustration in. */
export function reveal(node: Element | null) {
  if (matchMedia(reducedMotion).matches) return;
  node?.animate(
    [
      { opacity: 0, translate: "0 6px" },
      { opacity: 1, translate: "0 0" },
    ],
    { duration: 260, easing: "ease-out" },
  );
}
