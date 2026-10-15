import { useEffect, useInsertionEffect, useMemo, type ReactNode } from 'react';
import { WorkerPoolContext } from '@pierre/diffs/react';
import { WorkerPoolManager, type WorkerInitializationRenderOptions } from '@pierre/diffs/worker';
import RenderWorker from '@pierre/diffs/worker/worker.js?worker';

type Mode = 'word' | 'none';
type Pool = { manager: WorkerPoolManager; users: number };
const pools = new Map<Mode, Pool>();

/** Pierre's worker options belong to the pool, not the file. Two bounded pools isolate tab choices. */
export function DiffHighlightPool({
  mode,
  theme,
  children,
}: {
  mode: Mode;
  theme: WorkerInitializationRenderOptions['theme'];
  children: ReactNode;
}) {
  const pool = useMemo(() => {
    let entry = pools.get(mode);
    if (!entry) {
      entry = {
        manager: new WorkerPoolManager(
          { workerFactory: () => new RenderWorker(), poolSize: 1, totalASTLRUCacheSize: 32 },
          { theme, lineDiffType: mode },
        ),
        users: 0,
      };
      pools.set(mode, entry);
      // Pierre falls back to its local renderer if worker initialization fails.
      void entry.manager.initialize().catch(() => undefined);
    }
    return entry;
  }, [mode]);
  useInsertionEffect(() => {
    pool.users++;
    return () => {
      pool.users--;
      queueMicrotask(() => {
        if (!pool.users && pools.get(mode) === pool) {
          pools.delete(mode);
          pool.manager.terminate();
        }
      });
    };
  }, [pool, mode]);
  useEffect(() => {
    void pool.manager.setRenderOptions({ theme }).catch(() => undefined);
  }, [pool, theme]);
  return <WorkerPoolContext.Provider value={pool.manager}>{children}</WorkerPoolContext.Provider>;
}

if (import.meta.hot)
  import.meta.hot.dispose(() => {
    for (const pool of pools.values()) pool.manager.terminate();
    pools.clear();
  });
