import { useDetachedTabs } from './detached-tab-state';
import { useAppStore } from '../../store/app-store';
import { ApplicationShortcuts } from '../shortcuts/application-shortcuts';
import {
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import type { DetachedTabTarget, WorkspaceTab } from '@hearth/contracts';
import { HostEnvironmentContext, type HostEnvironment } from '@hearth/ui/lib/host-environment';
import { DetachedWindowHeader } from './detached-window-header';
import { tabSurfaces, tabTargetKey, tabWindows, type TabSurface as Surface } from './tab-hosts';

/** React always renders into this same container, even when its ownerDocument changes. */
export function TabSurface({
  target,
  tab,
  children,
  ...props
}: ComponentProps<'div'> & {
  target: DetachedTabTarget;
  tab: WorkspaceTab;
  children: ReactNode;
}) {
  const dock = useRef<HTMLDivElement>(null);
  const targetRef = useRef(target);
  targetRef.current = target;
  const surfaceRef = useRef<Surface | undefined>(undefined);
  const [container] = useState(() => {
    const element = document.createElement('div');
    element.className = 'relative flex h-full min-h-0 w-full min-w-0 flex-1 overflow-hidden';
    element.dataset.tabSurface = target.tabId;
    return element;
  });
  const [listeners] = useState<Surface['listeners']>(() => new Set());
  const [host, setHost] = useState<HostEnvironment>(() => ({
    window,
    document,
    overlayContainer: document.body,
    onMove: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  }));
  useLayoutEffect(() => {
    dock.current!.append(container);
    const surface: Surface = { container, dock: dock.current!, host, listeners, changed: setHost };
    surfaceRef.current = surface;
    const composing = (event: CompositionEvent) => {
      const element = event.target as HTMLElement;
      if (event.type === 'compositionstart') element.dataset.hearthComposing = 'true';
      else delete element.dataset.hearthComposing;
    };
    container.addEventListener('compositionstart', composing);
    container.addEventListener('compositionend', composing);
    return () => {
      container.removeEventListener('compositionstart', composing);
      container.removeEventListener('compositionend', composing);
      if (container.ownerDocument !== document) {
        // Resource deletion must also reclaim native DOM before the window can be destroyed.
        for (const listener of listeners) listener.before();
        dock.current?.append(container);
        for (const listener of listeners) listener.after();
        void window.hearth.detachedTabs.cancel(targetRef.current);
      }
      container.remove();
    };
  }, [container, listeners]);
  useLayoutEffect(() => {
    const surface = surfaceRef.current!;
    tabSurfaces.set(tabTargetKey(target), surface);
    return () => {
      tabSurfaces.delete(tabTargetKey(target));
    };
  }, [target.workspaceId, target.tabId]);
  const chatTitle = useAppStore((state) =>
    tab.kind === 'chat' && tab.status === 'ready'
      ? state.chatThreads[tab.threadId]?.snapshot?.thread.title
      : undefined,
  );
  const title =
    chatTitle ??
    ('customTitle' in tab && typeof tab.customTitle === 'string' ? tab.customTitle : tab.title);
  const detached = useDetachedTabs((state) =>
    state.states.find(
      (state) => state.workspaceId === target.workspaceId && state.tabId === target.tabId,
    ),
  );
  const visible = detached?.visible;
  const environment = useMemo(() => ({ ...host, visible }), [host, visible]);
  const child = tabWindows.get(tabTargetKey(target));
  const header = child?.document.querySelector('[data-tab-header]');
  useLayoutEffect(() => {
    if (child && !child.closed) child.document.title = title;
  }, [child, title]);
  return (
    <>
      <div ref={dock} {...props} />
      {createPortal(
        <HostEnvironmentContext value={environment}>{children}</HostEnvironmentContext>,
        container,
      )}
      {header
        ? createPortal(
            <HostEnvironmentContext value={environment}>
              <DetachedWindowHeader
                title={title}
                target={{ ...target, generation: detached?.generation }}
                tab={tab}
              />
              <ApplicationShortcuts
                hostWindow={child}
                detachedTab={{ ...target, kind: tab.kind as 'chat' | 'terminal' }}
              />
            </HostEnvironmentContext>,
            header,
          )
        : null}
    </>
  );
}
