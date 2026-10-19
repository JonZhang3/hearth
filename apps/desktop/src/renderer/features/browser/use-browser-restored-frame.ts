import type { RefObject } from 'react';
import { useLayoutEffect, useState } from 'react';

/** Hides a retained guest until its restored DOM bounds and Chromium pixels agree. */
export function useBrowserRestoredFrame({
  floating,
  visible,
  guestReady,
  tabId,
  webviewRef,
}: {
  floating: boolean;
  visible: boolean;
  guestReady: boolean;
  tabId: string;
  webviewRef: RefObject<Electron.WebviewTag | null>;
}) {
  const [state, setState] = useState({ floating, pending: false });
  // Update during render so the first restored commit is already hidden, including hidden Tabs.
  if (state.floating !== floating) setState({ floating, pending: !floating });

  useLayoutEffect(() => {
    const webview = webviewRef.current;
    if (!state.pending || floating || !visible || !guestReady || !webview) return;
    let disposed = false;
    let generation = 0;
    let frame: number | undefined;
    let inFlightSize = '';
    const measure = () => {
      const rect = webview.getBoundingClientRect();
      return {
        width: Math.round(rect.width * devicePixelRatio),
        height: Math.round(rect.height * devicePixelRatio),
      };
    };
    const schedule = () => {
      if (frame !== undefined) cancelAnimationFrame(frame);
      // The surface plane commits its new bounds in a sibling layout effect.
      frame = requestAnimationFrame(async () => {
        const size = measure();
        if (!size.width || !size.height) return;
        const key = `${size.width}:${size.height}`;
        if (key === inFlightSize) return;
        inFlightSize = key;
        const request = ++generation;
        let ready = true;
        try {
          ready = await window.hearth.browser.waitForFrame({
            tabId,
            webContentsId: webview.getWebContentsId(),
            ...size,
          });
        } catch {
          // A failed capture must not strand an otherwise usable Browser behind a hidden layer.
        }
        if (disposed || request !== generation) return;
        // Only a pending request can suppress another measurement. A completed request
        // must not block a retry if the viewport changes and then returns to its old size.
        inFlightSize = '';
        if (!ready) return;
        const current = measure();
        if (current.width !== size.width || current.height !== size.height) {
          schedule();
          return;
        }
        setState({ floating: false, pending: false });
      });
    };
    const observer = new ResizeObserver(schedule);
    observer.observe(webview);
    schedule();
    return () => {
      disposed = true;
      observer.disconnect();
      if (frame !== undefined) cancelAnimationFrame(frame);
    };
  }, [floating, guestReady, state.pending, tabId, visible, webviewRef]);

  return state.pending && !floating;
}
