import type { AgentCodeLanguage, AgentCodeTokenLines } from './agent-code';

interface Job {
  id: number;
  key: string;
  code: string;
  language: AgentCodeLanguage;
  theme: string;
  consumers: number;
  promise: Promise<AgentCodeTokenLines | undefined>;
  resolve: (lines?: AgentCodeTokenLines) => void;
}
let worker: Worker | undefined;
let idleTimer: ReturnType<typeof setTimeout> | undefined;
let sequence = 0;
let active: Job | undefined;
const jobs = new Map<string, Job>();
const cache = new Map<string, { lines: AgentCodeTokenLines; bytes: number }>();
let cachedBytes = 0;

export const agentCodeKey = (code: string, language: AgentCodeLanguage, theme = 'hearth') =>
  `${theme}\0${language}\0${code}`;

export function cachedAgentCode(key: string): AgentCodeTokenLines | undefined {
  const entry = cache.get(key);
  if (entry) {
    cache.delete(key);
    cache.set(key, entry);
  }
  return entry?.lines;
}

function remember(key: string, lines: AgentCodeTokenLines): void {
  const bytes =
    key.length * 2 +
    lines.reduce(
      (sum, line) =>
        sum +
        24 +
        line.reduce(
          (size, token) =>
            size +
            64 +
            2 * (token.content.length + (token.light?.length ?? 0) + (token.dark?.length ?? 0)),
          0,
        ),
      0,
    );
  if (bytes > 1024 * 1024) return;
  const previous = cache.get(key);
  if (previous) cachedBytes -= previous.bytes;
  cache.delete(key);
  cache.set(key, { lines, bytes });
  cachedBytes += bytes;
  while (cache.size > 160 || cachedBytes > 16 * 1024 * 1024) {
    const oldest = cache.keys().next().value!;
    cachedBytes -= cache.get(oldest)!.bytes;
    cache.delete(oldest);
  }
}

function disposeWorker(): void {
  clearTimeout(idleTimer);
  worker?.terminate();
  worker = undefined;
  for (const job of jobs.values()) job.resolve();
  jobs.clear();
  active = undefined;
}

function pump(): void {
  if (active) return;
  const job = jobs.values().next().value as Job | undefined;
  if (!job) {
    idleTimer = setTimeout(disposeWorker, 5 * 60_000);
    return;
  }
  clearTimeout(idleTimer);
  try {
    if (!worker) {
      worker = new Worker(new URL('./agent-code.worker.ts', import.meta.url), { type: 'module' });
      worker.onerror = disposeWorker;
      worker.onmessageerror = disposeWorker;
      worker.onmessage = (
        event: MessageEvent<{ id: number; lines?: AgentCodeTokenLines; error?: boolean }>,
      ) => {
        if (event.data.id !== active?.id) return;
        const completed = active;
        jobs.delete(completed.key);
        active = undefined;
        if (completed.consumers > 0 && event.data.lines) remember(completed.key, event.data.lines);
        completed.resolve(completed.consumers > 0 ? event.data.lines : undefined);
        if (event.data.error) {
          disposeWorker();
          return;
        }
        pump();
      };
    }
    active = job;
    worker.postMessage({ id: job.id, code: job.code, language: job.language, theme: job.theme });
  } catch {
    disposeWorker();
  }
}

/** Deduplicates consumers and keeps canceled queued work out of the single lazy Worker. */
export function requestAgentCode(code: string, language: AgentCodeLanguage, theme = 'hearth') {
  const key = agentCodeKey(code, language, theme);
  let job = jobs.get(key);
  if (!job) {
    let resolve!: Job['resolve'];
    const promise = new Promise<AgentCodeTokenLines | undefined>((done) => {
      resolve = done;
    });
    job = { id: ++sequence, key, code, language, theme, consumers: 0, promise, resolve };
    jobs.set(key, job);
  }
  job.consumers++;
  pump();
  let released = false;
  return {
    promise: job.promise,
    release() {
      if (released) return;
      released = true;
      job.consumers--;
      if (job.consumers === 0 && active !== job && jobs.get(key) === job) {
        jobs.delete(key);
        job.resolve();
      }
    },
  };
}
