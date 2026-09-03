type ChatDraftFlusher = () => Promise<void>;

const activeFlushers = new Map<string, ChatDraftFlusher>();
const retryFlushers = new Map<string, ChatDraftFlusher>();
const pendingFlushes = new Map<string, { flush: ChatDraftFlusher; promise: Promise<void> }>();
const pendingErrors = new Map<string, unknown>();
const latestAttemptByThread = new Map<string, number>();
let attemptSequence = 0;

/** Tracks unmount-triggered saves so application shutdown can still await them. */
function trackFlush(threadId: string, flush: ChatDraftFlusher): Promise<void> {
  const attempt = ++attemptSequence;
  latestAttemptByThread.set(threadId, attempt);
  const tracked = flush()
    .then(() => {
      if (latestAttemptByThread.get(threadId) === attempt) {
        pendingErrors.delete(threadId);
        if (retryFlushers.get(threadId) === flush) retryFlushers.delete(threadId);
      }
    })
    .catch((error) => {
      if (latestAttemptByThread.get(threadId) === attempt) pendingErrors.set(threadId, error);
    })
    .finally(() => {
      if (pendingFlushes.get(threadId)?.promise === tracked) pendingFlushes.delete(threadId);
      if (latestAttemptByThread.get(threadId) === attempt && !activeFlushers.has(threadId)) {
        latestAttemptByThread.delete(threadId);
      }
    });
  pendingFlushes.set(threadId, { flush, promise: tracked });
  return tracked;
}

/** Reuses an in-flight save for the same editor and serializes a replacement editor behind it. */
async function flushThread(threadId: string, flush: ChatDraftFlusher): Promise<void> {
  const pending = pendingFlushes.get(threadId);
  if (pending) {
    await pending.promise;
    if (pending.flush === flush && !pendingErrors.has(threadId)) return;
  }
  await trackFlush(threadId, flush);
}

/** Registers the latest mounted editor for a Thread and flushes it on unmount. */
export function registerChatDraftFlusher(threadId: string, flush: ChatDraftFlusher): () => void {
  retryFlushers.delete(threadId);
  activeFlushers.set(threadId, flush);
  return () => {
    if (activeFlushers.get(threadId) !== flush) return;
    activeFlushers.delete(threadId);
    retryFlushers.set(threadId, flush);
    void trackFlush(threadId, flush);
  };
}

/** Waits until mounted and recently unmounted Chat editors have persisted their latest draft. */
export async function flushChatDrafts(): Promise<void> {
  const flushers = new Map([...retryFlushers, ...activeFlushers]);
  await Promise.all([...flushers].map(([threadId, flush]) => flushThread(threadId, flush)));
  while (pendingFlushes.size > 0) await Promise.all([...pendingFlushes.values()].map(({ promise }) => promise));
  if (pendingErrors.size === 0) return;
  const errors = [...pendingErrors.values()];
  throw new AggregateError(errors, 'One or more Chat drafts could not be saved.');
}
