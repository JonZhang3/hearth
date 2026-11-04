import { diffLines } from 'diff';
import type { TurnDiffStore, StoredTurnDiff } from './turn-diff-store.ts';

interface Capture {
  workspace: string;
  token: string;
  ready: Promise<void>;
  finishing?: Promise<void>;
}

/** Owns workspace boundaries independently of Provider patch coverage and event timing. */
export class TurnChangeCapture {
  private readonly active = new Map<string, Capture>();
  private readonly recovered: Promise<void>;

  private readonly store: TurnDiffStore;
  constructor(store: TurnDiffStore) {
    this.store = store;
    this.recovered = store.recover().catch(() => undefined);
  }

  async begin(
    workspace: string,
    thread: string,
    token: string,
    root: string,
    continuation: boolean,
  ): Promise<void> {
    await this.recovered;
    const previous = this.active.get(thread);
    if (continuation && previous && !previous.finishing)
      return previous.ready.catch(() => undefined);
    await previous?.finishing;
    if (previous && !previous.finishing)
      await this.store.fail(thread, previous.token).catch(() => undefined);
    const capture: Capture = { workspace, token, ready: Promise.resolve() };
    this.active.set(thread, capture);
    capture.ready = this.store.begin(workspace, thread, token, root);
    // A failed baseline must not prevent Provider execution or claim complete results.
    await capture.ready.catch(() => undefined);
  }

  async bind(thread: string, turn: string): Promise<void> {
    const capture = this.active.get(thread);
    if (!capture) return;
    await capture.ready;
    if (capture.token === turn) return;
    const from = capture.token;
    capture.token = turn;
    capture.ready = this.store.bind(thread, from, turn);
    await capture.ready;
  }

  /** The same promise gates the next turn and coalesces duplicate terminal events. */
  finish(thread: string, turn: string, stopped?: Promise<unknown>): Promise<void> {
    const capture = this.active.get(thread);
    if (!capture) return Promise.resolve();
    if (capture.finishing) return capture.finishing;
    capture.finishing = (async () => {
      await stopped;
      await this.bind(thread, turn);
      const result = await this.store.finish(thread, turn);
      if (!result) return;
      const deadline = Date.now() + 30_000;
      for (const file of result.files) {
        if (Date.now() >= deadline) {
          result.meta.reasons.push('statistics-unavailable');
          break;
        }
        if (file.state !== 'text') continue;
        const counts = await countChanges(file);
        if (counts) Object.assign(file, counts);
        else result.meta.reasons.push('statistics-unavailable');
      }
      await this.store.replace(capture.workspace, thread, turn, result.files, result.meta);
    })()
      .catch(async () => {
        await this.store.fail(thread, capture.token).catch(() => undefined);
      })
      .finally(() => {
        if (this.active.get(thread) === capture) this.active.delete(thread);
      });
    return capture.finishing;
  }
}

/** Cooperative diffing bounds pathological files without blocking Provider event delivery. */
function countChanges(
  file: StoredTurnDiff,
): Promise<{ additions: number; deletions: number } | undefined> {
  const original = file.original ?? '';
  const modified = file.modified ?? '';
  // Pure additions/deletions need no alignment. Async diff schedules one timer per
  // edit distance, so even small new files can exhaust its wall-clock timeout.
  if (!original || !modified) {
    const lines = (text: string) => {
      if (!text) return 0;
      let count = text.endsWith('\n') ? 0 : 1;
      for (let index = 0; index < text.length; index++) {
        if (text.charCodeAt(index) === 10) count++;
      }
      return count;
    };
    return Promise.resolve({ additions: lines(modified), deletions: lines(original) });
  }
  return new Promise((resolve) => {
    diffLines(original, modified, {
      timeout: 2_000,
      callback: (parts) =>
        resolve(
          parts && {
            additions: parts.reduce((sum, part) => sum + (part.added ? part.count : 0), 0),
            deletions: parts.reduce((sum, part) => sum + (part.removed ? part.count : 0), 0),
          },
        ),
    });
  });
}
