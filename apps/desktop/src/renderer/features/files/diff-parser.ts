import type { FileDiffMetadata } from '@pierre/diffs';
import ParseWorker from './diff-parse.worker?worker';

export interface DiffInput {
  ignoreWhitespace?: boolean;
  path: string;
  original?: string;
  modified?: string;
  patch?: string;
}
let worker: Worker | undefined;
let sequence = 0;
const pending = new Map<
  number,
  { resolve(files: FileDiffMetadata[]): void; reject(error: Error): void }
>();
const jobs = new Map<string, Promise<FileDiffMetadata[]>>();
const cache = new Map<string, { files: FileDiffMetadata[]; bytes: number }>();
let cachedBytes = 0;

/** Bounded cross-mount reuse, including the source strings retained by each cache key. */
export function parseDiff(input: DiffInput): Promise<FileDiffMetadata[]> {
  const key = JSON.stringify(input);
  const hit = cache.get(key);
  if (hit) {
    cache.delete(key);
    cache.set(key, hit);
    return Promise.resolve(hit.files);
  }
  const running = jobs.get(key);
  if (running) return running;
  if (!worker) {
    worker = new ParseWorker();
    worker.onmessage = ({ data }) => {
      const request = pending.get(data.id);
      pending.delete(data.id);
      if (data.error) request?.reject(new Error('Invalid diff'));
      else request?.resolve(data.files);
    };
    worker.onerror = () => {
      for (const request of pending.values()) request.reject(new Error('Diff worker failed'));
      pending.clear();
      worker?.terminate();
      worker = undefined;
    };
  }
  const id = ++sequence;
  const job = new Promise<FileDiffMetadata[]>((resolve, reject) => {
    pending.set(id, { resolve, reject });
    worker!.postMessage({ ...input, id });
  })
    .then((files) => {
      const bytes =
        key.length * 2 +
        files.reduce(
          (sum, file) =>
            sum +
            (file.additionLines.join('').length + file.deletionLines.join('').length) * 2 +
            file.hunks.length * 512,
          0,
        );
      if (bytes <= 4 * 1024 * 1024) {
        cache.set(key, { files, bytes });
        cachedBytes += bytes;
        while (cache.size > 64 || cachedBytes > 16 * 1024 * 1024) {
          const oldest = cache.keys().next().value!;
          cachedBytes -= cache.get(oldest)!.bytes;
          cache.delete(oldest);
        }
      }
      return files;
    })
    .finally(() => jobs.delete(key));
  jobs.set(key, job);
  return job;
}
if (import.meta.hot)
  import.meta.hot.dispose(() => {
    worker?.terminate();
    for (const request of pending.values()) request.reject(new Error('Diff worker disposed'));
    pending.clear();
    jobs.clear();
    cache.clear();
    cachedBytes = 0;
  });
