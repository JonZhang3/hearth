import { useLayoutEffect, useRef } from 'react';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { WorkspaceSurfacePlane } from '../src/renderer/features/shell/workspace-tab-surfaces';

/** Exercises actual React commit ordering in the running development Renderer via dynamic import. */
export async function verifyWorkspaceSurfaceFirstMount(): Promise<void> {
  const host = document.createElement('div');
  document.body.appendChild(host);
  const reactRoot = createRoot(host);
  let parentRefWasNull = false;

  function Fixture() {
    const rootRef = useRef<HTMLDivElement>(null);
    function RefProbe() {
      useLayoutEffect(() => {
        parentRefWasNull = rootRef.current === null;
      }, []);
      return null;
    }
    return (
      <div
        ref={rootRef}
        data-workspace-tab-layout-root
        style={{ position: 'fixed', inset: 0, width: 640, height: 400 }}
      >
        <RefProbe />
        <div
          data-workspace-tab-anchor="fixture"
          style={{ position: 'absolute', left: 20, top: 40, width: 600, height: 360 }}
        />
        <WorkspaceSurfacePlane
          layoutRootRef={rootRef}
          anchorRevision="initial"
          tabIds={['fixture']}
        >
          <div data-workspace-retained-surface="fixture" />
        </WorkspaceSurfacePlane>
      </div>
    );
  }

  try {
    flushSync(() => reactRoot.render(<Fixture />));
    const surface = host.querySelector<HTMLElement>('[data-workspace-retained-surface]')!;
    if (!parentRefWasNull)
      throw new Error('Fixture did not exercise the cold-mount parent ref race.');
    if (!surface.hasAttribute('data-workspace-surface-placed'))
      throw new Error('Surface remained hidden on first commit.');
    if (surface.style.width !== '600px' || surface.style.height !== '360px')
      throw new Error('Initial anchor geometry was not applied.');
    const anchor = host.querySelector<HTMLElement>('[data-workspace-tab-anchor]')!;
    anchor.style.width = '500px';
    // Allow background Electron frame throttling while requiring an actual observer-driven update.
    const deadline = performance.now() + 3_000;
    while (surface.style.width !== '500px' && performance.now() < deadline) {
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    if (surface.style.width !== '500px')
      throw new Error(`Anchor resize did not update the retained surface: ${surface.style.width}`);
  } finally {
    flushSync(() => reactRoot.unmount());
    host.remove();
  }
}
