import type { TurnChangesInput, TurnChangesResult, TurnId } from '@hearth/contracts';
interface Request {
  input: TurnChangesInput;
  resolve(value: TurnChangesResult): void;
  reject(error: unknown): void;
}
let queue: Request[] = [];
/** Coalesces the visible timeline's summary requests into bounded IPC batches. */
export function loadTurnChanges(input: TurnChangesInput): Promise<TurnChangesResult> {
  return new Promise((resolve, reject) => {
    queue.push({ input, resolve, reject });
    if (queue.length !== 1) return;
    queueMicrotask(() => {
      const requests = queue;
      queue = [];
      const groups = new Map<string, Request[]>();
      for (const request of requests) {
        const key = `${request.input.workspaceId}:${request.input.threadId}`;
        groups.set(key, [...(groups.get(key) ?? []), request]);
      }
      for (const group of groups.values()) {
        const first = group[0]!.input;
        const ids = [...new Set(group.flatMap((request) => request.input.turnIds))];
        void (async () => {
          const results: TurnChangesResult = [];
          for (let offset = 0; offset < ids.length; offset += 100)
            results.push(
              ...(await window.hearth.git.turnChanges({
                ...first,
                turnIds: ids.slice(offset, offset + 100),
              })),
            );
          for (const request of group)
            request.resolve(
              results.filter((result) => request.input.turnIds.includes(result.turnId)),
            );
        })().catch((error) => {
          for (const request of group) request.reject(error);
        });
      }
    });
  });
}
