import { execFile } from 'node:child_process';
import { readdir, readFile } from 'node:fs/promises';
import { basename } from 'node:path';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);
let linuxUnits: Promise<{ ticksPerSecond: number; pageSize: number }> | undefined;

/** OS identity is deliberately separate from Terminal's application-side creation timestamp. */
export interface ProcessSample {
  pid: number;
  parentPid: number;
  startedAt: string;
  name: string;
  cpuMs: number | null;
  memory: number | null;
}

/** Parses cumulative ps CPU time, including long-lived and fractional-second processes. */
export function parseProcessCpuTime(value: string): number | null {
  const match = /^(?:(\d+)-)?(?:(\d+):)?(\d+):(\d+(?:\.\d+)?)$/.exec(value);
  if (!match) return null;
  const seconds = Number(match[4]);
  if (seconds >= 60) return null;
  const result =
    ((Number(match[1] ?? 0) * 24 + Number(match[2] ?? 0)) * 60 + Number(match[3])) * 60 + seconds;
  return Number.isFinite(result) ? result * 1_000 : null;
}

function metric(value: string, multiplier = 1): number | null {
  if (!/^\d+(?:\.\d+)?$/.test(value)) return null;
  const number = Number(value) * multiplier;
  return Number.isFinite(number) && number >= 0 ? number : null;
}

/** Never forward argv or environment variables to the Renderer. */
function processName(value: string): string {
  return basename(value.replaceAll('\\', '/'))
    .replace(/[\u0000-\u001f\u007f]/gu, ' ')
    .slice(0, 128);
}

export function parseUnixProcessSamples(output: string): ProcessSample[] {
  const rows: ProcessSample[] = [];
  for (const line of output.split('\n')) {
    const match =
      /^\s*(\d+)\s+(\d+)\s+(\S+)\s+(\S+)\s+(\w{3}\s+\w{3}\s+\d+\s+\d{2}:\d{2}:\d{2}\s+\d{4})\s+(.+?)\s*$/.exec(
        line,
      );
    if (!match || Number(match[1]) <= 0) continue;
    rows.push({
      pid: Number(match[1]),
      parentPid: Number(match[2]),
      startedAt: match[5]!.replace(/\s+/g, ' '),
      name: processName(match[6]!),
      cpuMs: parseProcessCpuTime(match[3]!),
      memory: metric(match[4]!, 1024),
    });
  }
  return rows;
}

export function parseWindowsProcessSamples(output: string): ProcessSample[] {
  const rows: ProcessSample[] = [];
  for (const line of output.split(/\r?\n/)) {
    const [pid, parentPid, memory, kernel, user, startedAt, name] = line.trim().split('\t');
    if (
      !pid ||
      !parentPid ||
      !startedAt ||
      !name ||
      !/^\d+$/.test(pid) ||
      !/^\d+$/.test(parentPid) ||
      !/^\d+$/.test(startedAt) ||
      Number(pid) <= 0
    )
      continue;
    const kernelMs = metric(kernel ?? '', 0.0001);
    const userMs = metric(user ?? '', 0.0001);
    rows.push({
      pid: Number(pid),
      parentPid: Number(parentPid),
      startedAt,
      name: processName(name),
      cpuMs: kernelMs === null || userMs === null ? null : kernelMs + userMs,
      memory: metric(memory ?? ''),
    });
  }
  return rows;
}

/** Reads kernel tick counters; formatted ps times on Linux discard sub-second CPU usage. */
export function parseLinuxProcessStat(
  stat: string,
  ticksPerSecond: number,
  pageSize: number,
): ProcessSample | undefined {
  const open = stat.indexOf('(');
  const close = stat.lastIndexOf(')');
  if (open < 1 || close < open || ticksPerSecond <= 0 || pageSize <= 0) return undefined;
  const pid = Number(stat.slice(0, open).trim());
  const fields = stat
    .slice(close + 1)
    .trim()
    .split(/\s+/);
  // stat starts with pid (comm), so field 3 (state) is index 0 here.
  const parentPid = Number(fields[1]);
  const startedAt = fields[19];
  if (
    !Number.isSafeInteger(pid) ||
    pid <= 0 ||
    !Number.isSafeInteger(parentPid) ||
    parentPid < 0 ||
    !startedAt ||
    !/^\d+$/.test(startedAt)
  )
    return undefined;
  const user = metric(fields[11] ?? '');
  const kernel = metric(fields[12] ?? '');
  return {
    pid,
    parentPid,
    startedAt,
    name: processName(stat.slice(open + 1, close)),
    cpuMs: user === null || kernel === null ? null : ((user + kernel) * 1000) / ticksPerSecond,
    memory: metric(fields[21] ?? '', pageSize),
  };
}

async function readLinuxProcessSamples(signal?: AbortSignal): Promise<ProcessSample[]> {
  const timeout = AbortSignal.timeout(5_000);
  const bounded = signal ? AbortSignal.any([signal, timeout]) : timeout;
  // These values are machine constants, not assumptions about a particular Linux architecture.
  linuxUnits ??= Promise.all(
    ['CLK_TCK', 'PAGESIZE'].map(async (name) => {
      const { stdout } = await execFileAsync('getconf', [name], {
        encoding: 'utf8',
        signal: bounded,
        timeout: 5_000,
        maxBuffer: 1024,
      });
      const value = Number(stdout.trim());
      if (!Number.isSafeInteger(value) || value <= 0)
        throw new Error('Invalid Linux sampling units.');
      return value;
    }),
  )
    .then(([ticksPerSecond, pageSize]) => ({
      ticksPerSecond: ticksPerSecond!,
      pageSize: pageSize!,
    }))
    .catch((error) => {
      linuxUnits = undefined;
      throw error;
    });
  const { ticksPerSecond, pageSize } = await linuxUnits;
  const pids = (await readdir('/proc')).filter((name) => /^\d+$/.test(name));
  const rows: ProcessSample[] = [];
  let cursor = 0;
  // Bounded filesystem concurrency avoids exhausting descriptors on process-heavy hosts.
  const results = await Promise.allSettled(
    Array.from({ length: Math.min(16, pids.length) }, async () => {
      while (cursor < pids.length) {
        bounded.throwIfAborted();
        const pid = pids[cursor++]!;
        try {
          const stat = await readFile(`/proc/${pid}/stat`, { encoding: 'utf8', signal: bounded });
          const row = parseLinuxProcessStat(stat, ticksPerSecond, pageSize);
          if (row && row.pid === Number(pid)) rows.push(row);
        } catch (error) {
          const code = (error as NodeJS.ErrnoException).code;
          if (!['ENOENT', 'ESRCH', 'EACCES', 'EPERM'].includes(code ?? '')) throw error;
        }
      }
    }),
  );
  for (const result of results) if (result.status === 'rejected') throw result.reason;
  bounded.throwIfAborted();
  if (!rows.length) throw new Error('No readable Linux process samples.');
  return rows;
}

/** One bounded host sweep serves every workspace; no shell or user-supplied arguments. */
export async function readProcessSamples(
  platform: NodeJS.Platform,
  signal?: AbortSignal,
): Promise<ProcessSample[]> {
  if (platform === 'linux') return readLinuxProcessSamples(signal);
  const windows = platform === 'win32';
  const args = windows
    ? [
        '-NoLogo',
        '-NoProfile',
        '-NonInteractive',
        '-Command',
        "$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'; " +
          '[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new(); ' +
          'Get-CimInstance Win32_Process -Property ProcessId,ParentProcessId,WorkingSetSize,KernelModeTime,UserModeTime,CreationDate,Name | ' +
          'ForEach-Object { if ($_.CreationDate) { [string]::Join([char]9, @($_.ProcessId,$_.ParentProcessId,$_.WorkingSetSize,[string]$_.KernelModeTime,[string]$_.UserModeTime,$_.CreationDate.ToUniversalTime().Ticks,$_.Name)) } }',
      ]
    : ['-axo', 'pid=,ppid=,time=,rss=,lstart=,comm='];
  const pending = execFileAsync(windows ? 'powershell.exe' : 'ps', args, {
    encoding: 'utf8',
    timeout: 5_000,
    maxBuffer: 10 * 1024 * 1024,
    windowsHide: true,
    signal,
    env: { ...process.env, LC_ALL: 'C', LANG: 'C' },
  });
  const samplingPid = pending.child.pid;
  const { stdout } = await pending;
  const rows = windows ? parseWindowsProcessSamples(stdout) : parseUnixProcessSamples(stdout);
  if (!rows.length) throw new Error('Process sampling returned no usable rows.');
  // The sampler itself must not inflate the Runtime bucket, especially PowerShell startup.
  const byPid = new Map(rows.map((row) => [row.pid, row]));
  return rows.filter((row) => {
    let current: ProcessSample | undefined = row;
    const seen = new Set<number>();
    while (current && !seen.has(current.pid)) {
      if (current.pid === samplingPid) return false;
      seen.add(current.pid);
      current = byPid.get(current.parentPid);
    }
    return true;
  });
}
