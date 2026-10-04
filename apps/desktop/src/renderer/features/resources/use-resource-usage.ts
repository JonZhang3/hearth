import { useCallback, useEffect, useRef, useState } from 'react';
import type { ResourceUsageSnapshot } from '@hearth/contracts';

/** Polling belongs to this small surface, never to the workbench's shared rendering state. */
export function useResourceUsage(expanded: boolean) {
  const [snapshot, setSnapshot] = useState<ResourceUsageSnapshot>();
  const [failed, setFailed] = useState(false);
  const [revision, setRevision] = useState(0);
  const refresh = useCallback(() => setRevision((value) => value + 1), []);
  const pending = useRef<Promise<ResourceUsageSnapshot> | undefined>(undefined);

  useEffect(() => {
    let active = true;
    let generation = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const interval = expanded ? 2_000 : 5_000;
    const visible = () => document.visibilityState !== 'hidden';
    const poll = async () => {
      if (!active || !visible()) return;
      const requestGeneration = ++generation;
      const startedAt = performance.now();
      try {
        if (!pending.current) {
          const request = window.hearth.resources.getSnapshot();
          pending.current = request;
          void request
            .finally(() => {
              if (pending.current === request) pending.current = undefined;
            })
            .catch(() => undefined);
        }
        const next = await pending.current;
        if (!active || requestGeneration !== generation) return;
        setSnapshot(next);
        setFailed(false);
      } catch {
        if (active && requestGeneration === generation) setFailed(true);
      } finally {
        if (active && requestGeneration === generation && visible()) {
          timer = setTimeout(
            () => void poll(),
            Math.max(250, interval - (performance.now() - startedAt)),
          );
        }
      }
    };
    const visibilityChanged = () => {
      generation += 1;
      clearTimeout(timer);
      if (document.visibilityState !== 'hidden') {
        // Values from before a long sleep are not presented as current while refreshing.
        setSnapshot((previous) =>
          previous?.collectedAt != null && Date.now() - previous.collectedAt > 15_000
            ? { ...previous, status: 'stale' }
            : previous,
        );
        void poll();
      }
    };
    const runtimeRestarted = () => {
      generation += 1;
      clearTimeout(timer);
      pending.current = undefined;
      setSnapshot(undefined);
      setFailed(false);
      void poll();
    };
    const stopRuntimeListener = window.hearth.lifecycle.onRuntimeRestart(runtimeRestarted);
    const stopResumeListener = window.hearth.system.onResume(visibilityChanged);
    document.addEventListener('visibilitychange', visibilityChanged);
    void poll();
    return () => {
      active = false;
      generation += 1;
      clearTimeout(timer);
      document.removeEventListener('visibilitychange', visibilityChanged);
      stopRuntimeListener();
      stopResumeListener();
    };
  }, [expanded, revision]);

  return { snapshot, failed, refresh };
}
