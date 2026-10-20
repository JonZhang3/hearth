import type { DetachedTabTarget } from '@hearth/contracts';
import type { HostEnvironment } from '@hearth/ui/lib/host-environment';

export interface TabSurface {
  container: HTMLElement;
  dock: HTMLElement;
  host: HostEnvironment;
  listeners: Set<{ before: () => void; after: () => void }>;
  changed: (host: HostEnvironment) => void;
}
export const tabSurfaces = new Map<string, TabSurface>();
export const tabWindows = new Map<string, Window>();
export const tabTargetKey = (target: DetachedTabTarget) => `${target.workspaceId}\0${target.tabId}`;

/** Moves the stable Portal target, preserving React, Lexical and Terminal identities. */
export async function moveTabSurface(target: DetachedTabTarget, destination?: Window) {
  const surface =
    tabSurfaces.get(tabTargetKey(target)) ??
    (target.generation
      ? [...tabSurfaces.values()].find(
          (surface) => surface.container.dataset.tabWindowGeneration === String(target.generation),
        )
      : undefined);
  if (!surface) throw new Error('The Tab presentation is unavailable.');
  // Adoption during composition discards the OS input session. Wait for its actual completion.
  if (surface.container.querySelector('[data-hearth-composing="true"]')) {
    await new Promise<void>((resolve) =>
      surface.container.addEventListener('compositionend', () => resolve(), { once: true }),
    );
  }
  const oldParent = surface.container.parentElement;
  const oldHost = surface.host;
  try {
    // End document-level selection drags before the nodes acquire a different ownerDocument.
    const oldDocument = surface.container.ownerDocument;
    oldDocument.dispatchEvent(
      new oldDocument.defaultView!.MouseEvent('mouseup', { bubbles: true, buttons: 0 }),
    );
    for (const listener of surface.listeners) listener.before();
    const parent =
      destination?.document.querySelector<HTMLElement>('[data-tab-content]') ?? surface.dock;
    parent.append(surface.container);
    const doc = parent.ownerDocument;
    surface.host = {
      ...surface.host,
      window: doc.defaultView!,
      document: doc,
      overlayContainer: doc.body,
    };
    surface.changed(surface.host);
    for (const listener of surface.listeners) listener.after();
    doc.defaultView!.dispatchEvent(new Event('resize'));
  } catch (error) {
    oldParent?.append(surface.container);
    surface.host = oldHost;
    surface.changed(oldHost);
    for (const listener of surface.listeners) listener.after();
    throw error;
  }
}
