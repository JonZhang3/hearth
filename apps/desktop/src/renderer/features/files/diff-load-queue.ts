let active = 0;
const waiting: Array<() => void> = [];
/** Bounds simultaneous file RPCs across all open diff surfaces. */
export async function loadDiffFile<T>(
  load: () => Promise<T>,
  signal: AbortSignal,
): Promise<T | undefined> {
  if (signal.aborted) return;
  await new Promise<void>((resolve) => {
    const start = () => {
      active++;
      resolve();
    };
    if (active < 4) start();
    else waiting.push(start);
  });
  try {
    return signal.aborted ? undefined : await load();
  } finally {
    active--;
    waiting.shift()?.();
  }
}
