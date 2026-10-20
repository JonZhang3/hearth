import { createContext, useContext } from 'react';

/** DOM capabilities for the window currently presenting a retained surface. */
export interface HostEnvironment {
  window: Window;
  document: Document;
  /** Native visibility is needed when Chromium background throttling is disabled. */
  visible?: boolean;
  overlayContainer: HTMLElement;
  /** Register native DOM bindings that must be released before cross-document adoption. */
  onMove: (listener: { before: () => void; after: () => void }) => () => void;
}
export const HostEnvironmentContext = createContext<HostEnvironment | undefined>(undefined);
const ignoreMoves: HostEnvironment['onMove'] = () => () => {};
export function useHostEnvironment(): HostEnvironment {
  const host = useContext(HostEnvironmentContext);
  return (
    host ?? {
      window: globalThis.window,
      document: globalThis.document,
      overlayContainer: globalThis.document?.body,
      onMove: ignoreMoves,
    }
  );
}

const hostListeners = new Set<() => void>();
let activeHost: Document | undefined;
const notifyHost = () => {
  for (const listener of hostListeners) listener();
};
/** Registers a presentation window so application-wide overlays can follow native focus. */
export function registerHostWindow(host: Window): () => void {
  const document = host.document;
  const focus = () => {
    activeHost = document;
    notifyHost();
  };
  host.addEventListener('focus', focus);
  if (host.document.hasFocus()) focus();
  return () => {
    host.removeEventListener('focus', focus);
    if (activeHost === document) {
      activeHost = undefined;
      notifyHost();
    }
  };
}
export function subscribeActiveHost(listener: () => void): () => void {
  hostListeners.add(listener);
  const focus = () => {
    activeHost = globalThis.document;
    notifyHost();
  };
  globalThis.window?.addEventListener('focus', focus);
  return () => {
    hostListeners.delete(listener);
    globalThis.window?.removeEventListener('focus', focus);
  };
}
export function activeHostDocument(): Document | undefined {
  return activeHost ?? globalThis.document;
}
