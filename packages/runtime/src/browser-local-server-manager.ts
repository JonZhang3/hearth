import { execFile as execFileCallback } from 'node:child_process';
import { promisify } from 'node:util';
import { resolve, sep } from 'node:path';
import type { BrowserLocalServer, WorkspaceId } from '@hearth/contracts';
import type { RuntimeStorage } from './storage.ts';
import { resolveLocalProcessCwd } from './terminal-execution-target.ts';
import type { InternalProcessRegistry } from './internal-process-registry.ts';

const execFile = promisify(execFileCallback);
const MAX_CANDIDATES = 64;
const MAX_VISIBLE_SERVERS = 8;
const WEB_PROBE_CONCURRENCY = 16;
const WEB_PROBE_CACHE_TTL_MS = 15_000;

interface ListenerProcess {
  pid: number;
  name: string;
  port: number;
}

interface ProcessDetails {
  parentPid: number;
  command: string;
}

interface CachedProbe {
  expiresAt: number;
  server?: BrowserLocalServer;
}

/** Discovers browser-ready local servers that belong to the current Workspace process tree. */
export class BrowserLocalServerManager {
  private readonly inFlight = new Map<WorkspaceId, Promise<BrowserLocalServer[]>>();
  private readonly probeCache = new Map<string, CachedProbe>();

  constructor(
    private readonly storage: RuntimeStorage,
    private readonly internalProcesses?: InternalProcessRegistry,
  ) {}

  async list(workspaceId: WorkspaceId): Promise<BrowserLocalServer[]> {
    const current = this.inFlight.get(workspaceId);
    if (current) return current;
    const pending = this.scan(workspaceId);
    this.inFlight.set(workspaceId, pending);
    try {
      return await pending;
    } finally {
      if (this.inFlight.get(workspaceId) === pending) this.inFlight.delete(workspaceId);
    }
  }

  /** Performs one bounded process and HTTP discovery pass for a Workspace. */
  private async scan(workspaceId: WorkspaceId): Promise<BrowserLocalServer[]> {
    const workspace = this.storage.getWorkspace(workspaceId);
    if (!workspace || workspace.availability !== 'available' || process.platform === 'win32')
      return [];

    const [listeners, processTree] = await Promise.all([
      listListeningProcesses(),
      readProcessTree(),
    ]);
    const candidates = filterInternalProcesses(listeners, this.internalProcesses).slice(
      0,
      MAX_CANDIDATES,
    );
    const cwdCache = new Map<number, Promise<string | undefined>>();
    const relatedPids = new Set(
      (
        await Promise.all(
          [...new Set(candidates.map((listener) => listener.pid))].map(async (pid) =>
            (await isWorkspaceProcess(pid, workspace.path, processTree, cwdCache))
              ? pid
              : undefined,
          ),
        )
      ).filter((pid): pid is number => pid !== undefined),
    );
    const related = candidates.filter((listener) => relatedPids.has(listener.pid));

    const unique = new Map<number, ListenerProcess>();
    for (const listener of related)
      if (!unique.has(listener.port)) unique.set(listener.port, listener);
    const probed = await mapWithConcurrency(
      [...unique.values()],
      WEB_PROBE_CONCURRENCY,
      (listener) => this.probeBrowserServer(listener),
    );
    return probed
      .filter((server): server is BrowserLocalServer => server !== undefined)
      .sort((left, right) => left.port - right.port)
      .slice(0, MAX_VISIBLE_SERVERS);
  }

  /** Reuses recent positive and negative web probes while the owning process is unchanged. */
  private async probeBrowserServer(
    listener: ListenerProcess,
  ): Promise<BrowserLocalServer | undefined> {
    const key = `${listener.pid}:${listener.port}`;
    const now = Date.now();
    const cached = this.probeCache.get(key);
    if (cached && cached.expiresAt > now) return cached.server;
    const server = await probeBrowserServer(listener);
    this.probeCache.set(key, { server, expiresAt: Date.now() + WEB_PROBE_CACHE_TTL_MS });
    for (const [cachedKey, value] of this.probeCache) {
      if (value.expiresAt <= now) this.probeCache.delete(cachedKey);
    }
    return server;
  }
}

/** Excludes Runtime-owned listeners while preserving user-owned services with the same process name. */
export function filterInternalProcesses(
  listeners: readonly ListenerProcess[],
  registry?: Pick<InternalProcessRegistry, 'has'>,
): ListenerProcess[] {
  return listeners.filter(({ pid }) => !registry?.has(pid));
}

/** Runs asynchronous work with a fixed upper bound and preserves input ordering. */
export async function mapWithConcurrency<T, R>(
  items: readonly T[],
  limit: number,
  task: (item: T) => Promise<R>,
): Promise<R[]> {
  const results = new Array<R>(items.length);
  let cursor = 0;
  const worker = async (): Promise<void> => {
    while (cursor < items.length) {
      const index = cursor++;
      results[index] = await task(items[index]!);
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, items.length) }, worker));
  return results;
}

/** Parses field-oriented lsof output without depending on localized table headings. */
export function parseListeningProcesses(output: string): ListenerProcess[] {
  const result: ListenerProcess[] = [];
  let pid: number | undefined;
  let name = '';
  for (const line of output.split(/\r?\n/u)) {
    if (line.startsWith('p')) {
      pid = Number.parseInt(line.slice(1), 10);
      name = '';
    } else if (line.startsWith('c')) {
      name = line.slice(1).trim();
    } else if (line.startsWith('n') && pid) {
      const port = Number.parseInt(/:(\d+)(?:\s|$)/u.exec(line)?.[1] ?? '', 10);
      if (Number.isInteger(port) && port > 0 && port <= 65_535)
        result.push({ pid, name: name || 'Local server', port });
    }
  }
  return result;
}

async function listListeningProcesses(): Promise<ListenerProcess[]> {
  try {
    const executable = process.platform === 'darwin' ? '/usr/sbin/lsof' : 'lsof';
    const { stdout } = await execFile(
      executable,
      ['-iTCP', '-sTCP:LISTEN', '-P', '-n', '-F', 'pcn'],
      { timeout: 2_000, maxBuffer: 512 * 1024 },
    );
    return parseListeningProcesses(stdout);
  } catch {
    return [];
  }
}

async function readProcessTree(): Promise<Map<number, ProcessDetails>> {
  try {
    const { stdout } = await execFile('ps', ['-axo', 'pid=,ppid=,command='], {
      timeout: 2_000,
      maxBuffer: 2 * 1024 * 1024,
    });
    const result = new Map<number, ProcessDetails>();
    for (const line of stdout.split(/\r?\n/u)) {
      const match = /^\s*(\d+)\s+(\d+)\s+(.+)$/u.exec(line);
      if (match) result.set(Number(match[1]), { parentPid: Number(match[2]), command: match[3]! });
    }
    return result;
  } catch {
    return new Map();
  }
}

async function isWorkspaceProcess(
  pid: number,
  workspacePath: string,
  processes: ReadonlyMap<number, ProcessDetails>,
  cwdCache: Map<number, Promise<string | undefined>>,
): Promise<boolean> {
  const root = resolve(workspacePath);
  const checked = new Set<number>();
  let currentPid = pid;
  while (currentPid > 1 && !checked.has(currentPid) && checked.size < 8) {
    checked.add(currentPid);
    const details = processes.get(currentPid);
    if (details?.command.includes(root)) return true;
    try {
      let lookup = cwdCache.get(currentPid);
      if (!lookup) {
        lookup = resolveLocalProcessCwd(currentPid, process.platform).catch(() => undefined);
        cwdCache.set(currentPid, lookup);
      }
      const cwd = await lookup;
      if (cwd && isPathWithin(root, cwd)) return true;
    } catch {
      // Processes can exit between listener discovery and CWD inspection.
    }
    currentPid = details?.parentPid ?? 0;
  }
  return false;
}

function isPathWithin(root: string, candidate: string): boolean {
  const normalizedRoot = resolve(root);
  const normalizedCandidate = resolve(candidate);
  return (
    normalizedCandidate === normalizedRoot ||
    normalizedCandidate.startsWith(`${normalizedRoot}${sep}`)
  );
}

async function probeBrowserServer(
  listener: ListenerProcess,
): Promise<BrowserLocalServer | undefined> {
  for (const protocol of ['http', 'https'] as const) {
    const url = `${protocol}://localhost:${listener.port}/`;
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 1_000);
    try {
      const response = await fetch(url, {
        signal: controller.signal,
        headers: { accept: 'text/html' },
      });
      const contentType = response.headers.get('content-type')?.toLowerCase() ?? '';
      if (response.ok && (contentType.includes('text/html') || contentType === '')) {
        await response.body?.cancel();
        return {
          host: 'localhost',
          port: listener.port,
          url,
          processName: listener.name,
          pid: listener.pid,
        };
      }
      await response.body?.cancel();
    } catch {
      // HTTPS and HTTP are tried independently because development servers vary.
    } finally {
      clearTimeout(timer);
    }
  }
  return undefined;
}
