const MIN_SHARED_TEXT_LENGTH = 2_048;
const MAX_SHARED_TEXT_BYTES = 16 * 1024 * 1024;

/** Shares repeated IPC text. Inputs must be immutable so weakly memoized rows stay valid. */
export function createChatTextSharing(maxBytes = MAX_SHARED_TEXT_BYTES) {
  const texts = new Map<string, string>();
  const objects = new WeakMap<object, object>();
  let bytes = 0;

  function share<T>(value: T): T {
    if (typeof value === 'string') {
      const size = value.length * 2 + 64;
      if (value.length < MIN_SHARED_TEXT_LENGTH || size > maxBytes) return value;
      const prior = texts.get(value);
      if (prior !== undefined) {
        texts.delete(value);
        texts.set(prior, prior);
        return prior as T;
      }
      texts.set(value, value);
      bytes += size;
      while (bytes > maxBytes) {
        const oldest = texts.keys().next().value!;
        texts.delete(oldest);
        bytes -= oldest.length * 2 + 64;
      }
      return value;
    }
    if (!value || typeof value !== 'object') return value;
    const known = objects.get(value);
    if (known) return known as T;
    const prototype = Object.getPrototypeOf(value);
    if (!Array.isArray(value) && prototype !== Object.prototype && prototype !== null) return value;

    // Weak memoization preserves immutable row identities without retaining discarded snapshots.
    const next = Array.isArray(value) ? new Array(value.length) : Object.create(prototype);
    objects.set(value, next);
    objects.set(next, next);
    for (const key of Object.keys(value))
      Object.defineProperty(next, key, {
        value: share((value as Record<string, unknown>)[key]),
        enumerable: true,
        configurable: true,
        writable: true,
      });
    return next as T;
  }

  return share;
}

export const shareChatText = createChatTextSharing();
