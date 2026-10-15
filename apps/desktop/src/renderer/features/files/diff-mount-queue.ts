const pending = new Set<() => void>();
let frame: number | undefined;

function drain() {
  frame = undefined;
  const mount = pending.values().next().value;
  if (mount) {
    pending.delete(mount);
    mount();
  }
  // Leave a paint between mounts so Pierre can reconcile the previous file's height.
  if (pending.size)
    frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(drain);
    });
}

/** Spread expensive Pierre mounts across frames; cancelled disclosures never mount. */
export function scheduleDiffMount(mount: () => void): () => void {
  pending.add(mount);
  frame ??= requestAnimationFrame(drain);
  return () => {
    pending.delete(mount);
    if (!pending.size && frame !== undefined) {
      cancelAnimationFrame(frame);
      frame = undefined;
    }
  };
}
