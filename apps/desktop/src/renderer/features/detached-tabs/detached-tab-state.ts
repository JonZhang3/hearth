import { registerHostWindow } from '@hearth/ui/lib/host-environment';
import { installNativeScrollbarActivity } from '../../theme/scrollbar-activity';
import { toast } from '@hearth/ui/components/sonner';
import { create } from 'zustand';
import { flushSync } from 'react-dom';
import {
  WorkspaceIdSchema,
  type DetachedTabState,
  type DetachedTabTarget,
} from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { moveTabSurface, tabSurfaces, tabTargetKey, tabWindows } from './tab-hosts';

export const useDetachedTabs = create<{ states: DetachedTabState[] }>(() => ({ states: [] }));
export function presentationMoved(states: DetachedTabState[], workspaceId: string, tabId: string) {
  return states.some(
    (state) =>
      state.workspaceId === workspaceId && state.tabId === tabId && state.phase !== 'preparing',
  );
}

/** Copies presentation styles only; no application bundle or business state is initialized in a child. */
function styleWindow(child: Window) {
  const doc = child.document;
  const syncStyles = () => {
    doc.head.querySelectorAll('[data-opener-style]').forEach((node) => node.remove());
    for (const source of document.head.querySelectorAll('style,link[rel="stylesheet"]')) {
      const clone = source.cloneNode(true) as HTMLElement;
      clone.dataset.openerStyle = '';
      doc.head.append(clone);
    }
  };
  const syncAttributes = () => {
    for (const attribute of [...document.documentElement.attributes])
      doc.documentElement.setAttribute(attribute.name, attribute.value);
    for (const attribute of [...doc.documentElement.attributes])
      if (!document.documentElement.hasAttribute(attribute.name))
        doc.documentElement.removeAttribute(attribute.name);
    doc.body.className = document.body.className;
  };
  syncStyles();
  syncAttributes();
  const disposeScrollbars = installNativeScrollbarActivity(child.document);
  const disposeHost = registerHostWindow(child);
  const interaction = () => window.dispatchEvent(new Event('hearth-host-interaction'));
  const events = ['focus', 'pointerdown', 'keydown'] as const;
  for (const event of events) child.addEventListener(event, interaction, { passive: true });
  const observer = new MutationObserver((records) => {
    if (child.closed) return;
    if (records.some(({ target }) => document.head.contains(target))) syncStyles();
    if (
      records.some(({ target }) => target === document.documentElement || target === document.body)
    )
      syncAttributes();
  });
  observer.observe(document.head, { childList: true, subtree: true, characterData: true });
  observer.observe(document.documentElement, { attributes: true });
  observer.observe(document.body, { attributes: true });
  return () => {
    observer.disconnect();
    disposeScrollbars();
    disposeHost();
    for (const event of events) child.removeEventListener(event, interaction);
  };
}
const relocating = new Set<string>();
const relocationDestinations = new Set<string>();
let nativeStates: DetachedTabState[] = [];
const windowCleanups = new Map<string, () => void>();

/** Native windows are opened by the single Renderer using a Main-issued one-use ticket. */
export async function openDetachedTab(target: DetachedTabTarget) {
  await useAppStore.getState().pinTab(target.tabId);
  const ticket = await window.hearth.detachedTabs.open(target);
  if (!ticket) return;
  let child: Window | null = null;
  let childDocument: Document | undefined;
  try {
    child = window.open('about:blank', ticket);
    if (!child) throw new Error('Could not create the Tab window.');
    const doc = child.document;
    childDocument = doc;
    const base = doc.createElement('base');
    base.href = document.baseURI;
    doc.head.append(base);
    doc.body.innerHTML =
      '<div data-tab-host class="bg-canvas text-foreground flex h-dvh min-h-0 flex-col overflow-hidden"><div data-tab-header></div><main data-tab-content class="relative flex min-h-0 flex-1 overflow-hidden"></main></div>';
    const key = tabTargetKey(target);
    tabWindows.set(key, child);
    windowCleanups.set(key, styleWindow(child));
    flushSync(() => useDetachedTabs.setState((state) => ({ states: [...state.states] })));
    // A background Tab may mount for the first time in response to the preparing state.
    for (let attempt = 0; !tabSurfaces.has(key) && attempt < 100; attempt++)
      await new Promise((resolve) => window.setTimeout(resolve, 10));
    const generation = useDetachedTabs
      .getState()
      .states.find((state) => tabTargetKey(state) === key)?.generation;
    if (generation)
      tabSurfaces.get(key)!.container.dataset.tabWindowGeneration = String(generation);
    await Promise.all(
      [...doc.querySelectorAll<HTMLLinkElement>('link[rel="stylesheet"]')].map((link) =>
        link.sheet
          ? Promise.resolve()
          : new Promise<void>((resolve, reject) => {
              link.addEventListener('load', () => resolve(), { once: true });
              link.addEventListener(
                'error',
                () => reject(new Error('Could not load the window styles.')),
                { once: true },
              );
            }),
      ),
    );
    await doc.fonts.ready;
    await moveTabSurface(target, child);
    await window.hearth.detachedTabs.ready(target, ticket);
    if (
      child.closed ||
      useDetachedTabs
        .getState()
        .states.some((state) => tabTargetKey(state) === key && state.phase === 'returning')
    )
      return;
    const model = useAppStore.getState();
    const session = model.workspaceSession;
    if (session?.workspaceId === target.workspaceId && session.activeTabId === target.tabId) {
      const ids =
        session.tabGroups.find((group) => group.tabIds.includes(target.tabId))?.tabIds ?? [];
      const index = ids.indexOf(target.tabId);
      const adjacent = ids[index - 1] ?? ids[index + 1];
      if (adjacent) await model.activateTab(adjacent);
    }
  } catch (error) {
    if (
      childDocument &&
      tabSurfaces.get(tabTargetKey(target))?.container.ownerDocument === childDocument
    )
      await moveTabSurface(target).catch(() => undefined);
    await window.hearth.detachedTabs.cancel(target, ticket);
    if (child) cleanupWindow(target, child);
    throw error;
  }
}
function cleanupWindow(target: DetachedTabTarget, expected?: Window) {
  const key = tabTargetKey(target);
  if (expected && tabWindows.get(key) !== expected) return;
  windowCleanups.get(key)?.();
  windowCleanups.delete(key);
  tabWindows.delete(key);
}

/** Installs the shared Renderer lifecycle once; children have no bootstrap or business bridge. */
export function initializeDetachedTabs() {
  window.hearth.detachedTabs.onChanged((states) => {
    nativeStates = states;
    // Keep a moving Tab's old locator until its canonical sessions and host commit together.
    if (relocating.size)
      states = [
        ...states.filter(
          (state) =>
            !relocating.has(tabTargetKey(state)) &&
            !relocationDestinations.has(tabTargetKey(state)),
        ),
        ...useDetachedTabs.getState().states.filter((state) => relocating.has(tabTargetKey(state))),
      ];
    for (const old of useDetachedTabs.getState().states)
      if (!states.some((state) => tabTargetKey(state) === tabTargetKey(old))) {
        const surface = tabSurfaces.get(tabTargetKey(old));
        if (surface && surface.container.ownerDocument !== document)
          void moveTabSurface(old).catch(console.error);
        cleanupWindow(old);
      }
    useDetachedTabs.setState({ states });
  });
  window.hearth.detachedTabs.onClose((target) => {
    void useAppStore
      .getState()
      .closeTab(target.tabId, false, target.workspaceId)
      .catch((error) => toast.error(String(error)));
  });
  window.hearth.detachedTabs.onReturn(({ target, activate }) => {
    void (async () => {
      const child = tabWindows.get(tabTargetKey(target));
      try {
        await moveTabSurface(target);
        if (activate) {
          const model = useAppStore.getState();
          const workspace = model.projects
            .flatMap((project) => project.workspaces)
            .find((workspace) => workspace.id === target.workspaceId);
          if (workspace) await model.selectWorkspace(workspace);
          await useAppStore.getState().activateTab(target.tabId);
        }
        // The native window is destroyed only after its live content is safely back in the opener.
        await window.hearth.detachedTabs.returned(target);
        cleanupWindow(target);
      } catch (error) {
        if (child && !child.closed) await moveTabSurface(target, child);
        await window.hearth.detachedTabs.returned(target, false);
        await window.hearth.detachedTabs.focus(target);
        throw error;
      }
    })().catch((error) => {
      if (!activate) toast.error(String(error));
    });
  });
  window.hearth.detachedTabs.onNotification((target) => {
    if (target.kind === 'terminal-pane')
      void useAppStore
        .getState()
        .selectTerminalPane(
          WorkspaceIdSchema.parse(target.workspaceId),
          target.tabId,
          target.paneId,
        );
  });
  window.hearth.detachedTabs.onFreeze((frozen) => {
    for (const doc of [
      document,
      ...[...tabWindows.values()].filter((host) => !host.closed).map((host) => host.document),
    ]) {
      doc.body.inert = frozen;
      if (frozen) (doc.activeElement as HTMLElement | null)?.blur?.();
    }
  });
  window.hearth.detachedTabs.onFlush((id) => {
    void useAppStore
      .getState()
      .flushAllChatDrafts()
      .then(
        () => window.hearth.detachedTabs.flushed(id, true),
        () => window.hearth.detachedTabs.flushed(id, false),
      );
  });
}

/** Rebinds native resource metadata when an empty Chat moves; its Portal target remains unchanged. */
export async function relocateDetachedTab(
  source: DetachedTabTarget,
  destination: DetachedTabTarget,
  commit: () => void,
): Promise<boolean> {
  const key = tabTargetKey(source);
  const child = tabWindows.get(key);
  if (!child) {
    commit();
    return false;
  }
  relocating.add(key);
  relocationDestinations.add(tabTargetKey(destination));
  try {
    await window.hearth.detachedTabs.relocate(source, destination);
  } catch (error) {
    relocating.delete(key);
    relocationDestinations.delete(tabTargetKey(destination));
    throw error;
  }
  if (child.closed) {
    cleanupWindow(source);
    flushSync(() => {
      useDetachedTabs.setState({ states: nativeStates });
      commit();
    });
    relocating.delete(key);
    relocationDestinations.delete(tabTargetKey(destination));
    return true;
  }
  tabWindows.delete(key);
  tabWindows.set(tabTargetKey(destination), child);
  const cleanup = windowCleanups.get(key);
  windowCleanups.delete(key);
  if (cleanup) windowCleanups.set(tabTargetKey(destination), cleanup);
  flushSync(() => {
    useDetachedTabs.setState((state) => ({
      states: state.states.map((tab) =>
        tabTargetKey(tab) === key
          ? {
              ...(nativeStates.find((state) => state.generation === tab.generation) ?? tab),
              ...destination,
            }
          : tab,
      ),
    }));
    commit();
  });
  relocating.delete(key);
  relocationDestinations.delete(tabTargetKey(destination));
  return true;
}
