import {
  execFile,
  spawn as spawnChild,
  type ChildProcessWithoutNullStreams,
} from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { homedir, hostname } from 'node:os';
import {
  accessSync,
  constants,
  existsSync,
  mkdirSync,
  readFileSync,
  unlinkSync,
  writeFileSync,
} from 'node:fs';
import { readlink } from 'node:fs/promises';
import { basename, join } from 'node:path';
import { createRequire } from 'node:module';
import { promisify } from 'node:util';
import type * as NodePty from 'node-pty';
import {
  TerminalAgentKindSchema,
  type ProcessIdentity,
  type ResourceOwnershipRecord,
  type TerminalCreateParams,
  type TerminalExecutionTarget,
  type TerminalExit,
  type TerminalAgentKind,
} from '@hearth/contracts';
import { HearthRuntimeError } from './errors.ts';
import { buildSystemSshArgs, findSystemSsh } from './ssh-config.ts';
import type { SshTargetManager } from './ssh-target-manager.ts';
import { prepareLocalShellLaunch } from './terminal-shell-integration.ts';

const runtimeRequire = createRequire(typeof __filename === 'string' ? __filename : import.meta.url);
const resourcesPath = (process as NodeJS.Process & { resourcesPath?: string }).resourcesPath;
const packagedNodePtyPath = resolvePackagedNodePtyPath(resourcesPath);
const pty: typeof NodePty = runtimeRequire(packagedNodePtyPath ?? 'node-pty');
const execFileAsync = promisify(execFile);

/**
 * Resolves the copied native module only in a packaged application.
 * Electron also exposes resourcesPath during development, where the module is
 * resolved from the workspace dependencies instead.
 */
export function resolvePackagedNodePtyPath(
  electronResourcesPath: string | undefined,
  fileExists: (path: string) => boolean = existsSync,
): string | undefined {
  if (!electronResourcesPath) return undefined;
  const candidate = join(electronResourcesPath, 'node-pty', 'lib', 'index.js');
  return fileExists(candidate) ? candidate : undefined;
}

interface OwnershipHelper {
  release(killOwnedProcesses: boolean): void;
}

export interface TerminalProcessHandle {
  readonly identity: ProcessIdentity;
  readonly ownershipScope: ResourceOwnershipRecord['ownershipScope'];
  readonly target: TerminalExecutionTarget;
  readonly shellName: string;
  readonly commandMarkers: boolean;
  resolveCwd(): Promise<string | undefined>;
  inspectClose(): Promise<{ requiresConfirmation: boolean; processName?: string }>;
  inspectForeground(): Promise<{
    kind: 'agent' | 'shell' | 'other' | 'unknown';
    agent?: TerminalAgentKind;
  }>;
  onData(listener: (data: string) => void): () => void;
  onExit(listener: (exit: { code: number; signal?: number }) => void): () => void;
  write(data: string): void;
  resize(cols: number, rows: number): void;
  pause(): void;
  resume(): void;
  clear(): void;
  /** Releases a deferred Provider CLI after the Renderer can answer terminal queries. */
  releaseAgentLaunch(): void;
  signal(signal: 'SIGHUP' | 'SIGINT' | 'SIGTERM' | 'SIGKILL' | 'SIGWINCH'): void;
  releaseOwnershipHelper(killOwnedProcesses?: boolean): void;
}

export interface ExecutionTargetAdapter {
  readonly kind: TerminalExecutionTarget['kind'];
  spawn(
    input: TerminalCreateParams,
    cwd: string,
    options?: TerminalSpawnOptions,
  ): Promise<TerminalProcessHandle>;
}

export interface TerminalSpawnOptions {
  environment?: Record<string, string>;
  /** Provider environments are complete; merging the host environment would undo instance isolation. */
  replaceEnvironment?: boolean;
  agentLaunch?: { agent: TerminalAgentKind; executable: string; args: string[] };
}

class NodePtyHandle implements TerminalProcessHandle {
  readonly identity: ProcessIdentity;
  private helper?: OwnershipHelper;
  private reportedCwd: string;
  private oscTail = '';

  constructor(
    private readonly child: NodePty.IPty,
    readonly target: TerminalExecutionTarget,
    readonly ownershipScope: ResourceOwnershipRecord['ownershipScope'],
    private readonly processName: string,
    readonly shellName: string,
    readonly commandMarkers: boolean,
    initialCwd: string,
    superviseUnixGroup: boolean,
    ownershipHelper?: OwnershipHelper,
    private readonly agentStatePath?: string,
    private readonly agentReadyPath?: string,
  ) {
    this.identity = { pid: child.pid, creationTime: Date.now() };
    this.reportedCwd = initialCwd;
    this.helper =
      ownershipHelper ?? (superviseUnixGroup ? startUnixOwnershipHelper(child.pid) : undefined);
  }

  onData(listener: (data: string) => void): () => void {
    const disposable = this.child.onData((data) => {
      this.captureReportedCwd(data);
      listener(data);
    });
    return () => disposable.dispose();
  }

  /** Reads the local shell's operating-system CWD, falling back to a validated OSC 7 report. */
  async resolveCwd(): Promise<string | undefined> {
    if (this.target.kind !== 'local') return undefined;
    try {
      return (await resolveLocalProcessCwd(this.child.pid, process.platform)) ?? this.reportedCwd;
    } catch {
      // The shell may exit between link discovery and inspection; the last validated report remains usable.
    }
    return this.reportedCwd;
  }

  /** Preserves incomplete control sequences across PTY chunks and records the last local OSC 7 path. */
  private captureReportedCwd(data: string): void {
    const combined = `${this.oscTail}${data}`;
    const pattern = /\x1b\]7;([^\x07\x1b]*)(?:\x07|\x1b\\)/gu;
    for (const match of combined.matchAll(pattern)) {
      const cwd = parseLocalFileUrl(match[1] ?? '', process.platform, this.reportedCwd);
      if (cwd) this.reportedCwd = cwd;
    }
    const incompleteStart = combined.lastIndexOf('\x1b]7;');
    const incomplete = incompleteStart >= 0 ? combined.slice(incompleteStart) : '';
    this.oscTail =
      incomplete.length <= 32_768 && !/(?:\x07|\x1b\\)/u.test(incomplete) ? incomplete : '';
  }

  onExit(listener: (exit: { code: number; signal?: number }) => void): () => void {
    const disposable = this.child.onExit(({ exitCode, signal }) =>
      listener({ code: exitCode, ...(signal !== undefined ? { signal } : {}) }),
    );
    return () => disposable.dispose();
  }

  write(data: string): void {
    this.child.write(data);
  }
  resize(cols: number, rows: number): void {
    this.child.resize(cols, rows);
  }
  pause(): void {
    this.child.pause();
  }
  resume(): void {
    this.child.resume();
  }
  clear(): void {
    this.child.clear();
  }

  /** Creates the one-shot runner gate without recreating it after a repeated ready request. */
  releaseAgentLaunch(): void {
    if (!this.agentReadyPath || this.agentLaunchReleased) return;
    writeFileSync(this.agentReadyPath, 'ready\n', { mode: 0o600 });
    this.agentLaunchReleased = true;
  }

  async inspectClose(): Promise<{ requiresConfirmation: boolean; processName?: string }> {
    if (this.target.kind !== 'local') {
      return { requiresConfirmation: true, processName: this.processName };
    }
    const agentIsRunning = this.agentStatePath
      ? readAgentRunnerState(this.agentStatePath) === 'agent'
      : false;
    const requiresConfirmation =
      agentIsRunning ||
      (process.platform === 'win32'
        ? await hasWindowsDescendantProcess(this.child.pid)
        : await hasUnixForegroundProcess(this.child.pid));
    return {
      requiresConfirmation,
      ...(requiresConfirmation ? { processName: this.processName } : {}),
    };
  }

  /** Identifies the local foreground command without treating an unavailable process table as exit proof. */
  async inspectForeground(): Promise<{
    kind: 'agent' | 'shell' | 'other' | 'unknown';
    agent?: TerminalAgentKind;
  }> {
    if (this.target.kind !== 'local') return { kind: 'unknown' };
    const runnerState = this.agentStatePath ? readAgentRunnerState(this.agentStatePath) : undefined;
    if (runnerState === 'agent') return { kind: 'agent' };
    if (process.platform === 'win32') {
      const descendants = await readWindowsDescendantProcesses(this.child.pid);
      if (!descendants) return { kind: 'unknown' };
      for (const process of descendants) {
        const agent = recognizeTerminalAgentProcess(process.processName, process.commandLine);
        if (agent) return { kind: 'agent', agent };
      }
      return descendants.length > 0 ? { kind: 'other' } : { kind: 'shell' };
    }
    const foregroundChain = await readUnixForegroundProcessChain(this.child.pid);
    if (!foregroundChain?.length) return { kind: 'unknown' };
    for (const process of foregroundChain) {
      const agent = recognizeTerminalAgentProcess(process.processName, process.commandLine);
      if (agent) return { kind: 'agent', agent };
    }
    const base = executableBaseName(foregroundChain[0]?.processName ?? '');
    const shell =
      this.shellName
        .split('/')
        .at(-1)
        ?.toLowerCase()
        .replace(/\.exe$/u, '') ?? '';
    return base === shell ? { kind: 'shell' } : { kind: 'other' };
  }

  signal(signal: 'SIGHUP' | 'SIGINT' | 'SIGTERM' | 'SIGKILL' | 'SIGWINCH'): void {
    if (this.target.kind === 'ssh' && signal === 'SIGINT') {
      this.child.write('\x03');
      return;
    }
    if (signal === 'SIGWINCH') return;
    try {
      if (process.platform === 'win32') this.child.kill();
      else process.kill(-this.child.pid, signal);
    } catch (error) {
      throw new HearthRuntimeError(
        'TERMINAL_SIGNAL_FAILED',
        `Cannot send ${signal} to terminal process.`,
        true,
        undefined,
        {
          platform: process.platform,
          message: error instanceof Error ? error.message : String(error),
        },
      );
    }
  }

  releaseOwnershipHelper(killOwnedProcesses = false): void {
    if (this.agentStatePath) {
      try {
        unlinkSync(this.agentStatePath);
      } catch {
        /* The runner may already have removed its ephemeral state. */
      }
    }
    if (this.agentReadyPath) {
      try {
        unlinkSync(this.agentReadyPath);
      } catch {
        /* The runner may already have consumed its ephemeral gate. */
      }
    }
    if (!this.helper) return;
    this.helper.release(killOwnedProcesses);
    this.helper = undefined;
  }

  private agentLaunchReleased = false;
}

/** Resolves a local process CWD without relying on optional shell control sequences. */
export async function resolveLocalProcessCwd(
  pid: number,
  platform: NodeJS.Platform,
): Promise<string | undefined> {
  if (platform === 'linux') return readlink(`/proc/${pid}/cwd`);
  if (platform !== 'darwin') return undefined;
  const { stdout } = await execFileAsync(
    '/usr/sbin/lsof',
    ['-a', '-p', String(pid), '-d', 'cwd', '-Fn'],
    {
      timeout: 1_000,
      maxBuffer: 16 * 1024,
    },
  );
  return parseMacProcessCwd(stdout);
}

/** Extracts the cwd pathname from the field-oriented output produced by macOS lsof. */
export function parseMacProcessCwd(output: string): string | undefined {
  const pathLine = output.split(/\r?\n/u).find((line) => line.startsWith('n'));
  return pathLine && pathLine.length > 1 ? pathLine.slice(1) : undefined;
}

/** Accepts only file URLs that identify the local machine and normalizes platform path syntax. */
export function parseLocalFileUrl(
  value: string,
  platform: NodeJS.Platform,
  currentCwd = '',
): string | undefined {
  try {
    const url = new URL(value);
    if (url.protocol !== 'file:') return undefined;
    const localHosts = new Set(['', 'localhost', hostname().toLowerCase()]);
    const pathname = decodeURIComponent(url.pathname);
    if (platform !== 'win32')
      return localHosts.has(url.hostname.toLowerCase()) ? pathname : undefined;

    const drivePath = pathname.replace(/^\/([A-Za-z]:[\/])/, '$1');
    if (drivePath !== pathname) return drivePath;
    const uncHost = /^\\\\([^\\]+)\\/u.exec(currentCwd)?.[1];
    if (uncHost && url.hostname.toLowerCase() === uncHost.toLowerCase()) {
      return `\\\\${url.hostname}${pathname.replaceAll('/', '\\')}`;
    }
    return localHosts.has(url.hostname.toLowerCase()) ? pathname : undefined;
  } catch {
    return undefined;
  }
}

/** Detects whether the PTY foreground process group differs from its interactive shell. */
export async function hasUnixForegroundProcess(rootPid: number): Promise<boolean> {
  for (let attempt = 0; attempt < 5; attempt += 1) {
    try {
      const { stdout } = await execFileAsync('/bin/ps', ['-o', 'tpgid=', '-p', String(rootPid)], {
        timeout: 1_000,
        maxBuffer: 16 * 1024,
      });
      const foregroundGroup = Number(stdout.trim());
      if (Number.isInteger(foregroundGroup) && foregroundGroup > 0) {
        return foregroundGroup !== rootPid;
      }
    } catch {
      break;
    }
    await new Promise<void>((resolve) => setTimeout(resolve, 20));
  }
  // A failed or not-yet-ready inspection must not silently authorize a destructive close.
  return true;
}

interface InspectedProcess {
  pid: number;
  parentPid: number;
  processGroupId?: number;
  processName: string;
  commandLine: string;
}

/** Reads the foreground process and its ancestors so nested shells remain owned by the outer Agent. */
async function readUnixForegroundProcessChain(
  rootPid: number,
): Promise<InspectedProcess[] | undefined> {
  try {
    const { stdout: groupOutput } = await execFileAsync(
      '/bin/ps',
      ['-o', 'tpgid=', '-p', String(rootPid)],
      {
        timeout: 1_000,
        maxBuffer: 16 * 1024,
      },
    );
    const foregroundGroup = Number(groupOutput.trim());
    if (!Number.isInteger(foregroundGroup) || foregroundGroup <= 0) return undefined;
    const { stdout } = await execFileAsync('/bin/ps', ['-axo', 'pid=,ppid=,pgid=,comm=,args='], {
      timeout: 1_000,
      maxBuffer: 2 * 1024 * 1024,
    });
    const processes = new Map<number, InspectedProcess>();
    for (const line of stdout.split(/\r?\n/u)) {
      const match = /^\s*(\d+)\s+(\d+)\s+(\d+)\s+(\S+)(?:\s+(.*))?$/u.exec(line);
      if (!match) continue;
      const process = {
        pid: Number(match[1]),
        parentPid: Number(match[2]),
        processGroupId: Number(match[3]),
        processName: match[4] ?? '',
        commandLine: match[5] ?? '',
      };
      processes.set(process.pid, process);
    }
    const chain: InspectedProcess[] = [];
    const visited = new Set<number>();
    const foregroundProcesses = [...processes.values()].filter(
      (process) => process.processGroupId === foregroundGroup,
    );
    for (const foregroundProcess of foregroundProcesses) {
      let current: InspectedProcess | undefined = foregroundProcess;
      while (current && !visited.has(current.pid)) {
        chain.push(current);
        visited.add(current.pid);
        if (current.pid === rootPid) break;
        current = processes.get(current.parentPid);
      }
    }
    return chain.length > 0 ? chain : undefined;
  } catch {
    return undefined;
  }
}

const INTERPRETER_AGENT_PATHS: Partial<Record<TerminalAgentKind, readonly string[]>> = {
  codex: ['/@openai/codex/', '/codex/bin/'],
  claude: ['/@anthropic-ai/claude-code/'],
  pi: ['/@mariozechner/pi-coding-agent/'],
  opencode: ['/opencode-ai/'],
};

/** Recognizes supported Provider CLIs from either native executables or fixed interpreter entrypoint paths. */
export function recognizeTerminalAgentProcess(
  processName: string,
  commandLine = '',
): TerminalAgentKind | undefined {
  const base = executableBaseName(processName);
  const direct = TerminalAgentKindSchema.options.find(
    (candidate) => base === candidate || base.startsWith(`${candidate}-`),
  );
  if (direct) return direct;
  if (!['node', 'bun', 'python', 'python3'].includes(base)) return undefined;
  const entrypoint = readInterpreterEntrypoint(commandLine, base);
  if (!entrypoint) return undefined;
  const normalizedEntrypoint = entrypoint.toLowerCase().replaceAll('\\', '/');
  return TerminalAgentKindSchema.options.find((candidate) =>
    INTERPRETER_AGENT_PATHS[candidate]?.some((path) => normalizedEntrypoint.includes(path)),
  );
}

/** Extracts only the interpreter entrypoint, excluding arbitrary command arguments from identity matching. */
function readInterpreterEntrypoint(commandLine: string, interpreter: string): string | undefined {
  const tokens: string[] = [];
  const pattern = /"([^"]*)"|'([^']*)'|(\S+)/gu;
  for (const match of commandLine.matchAll(pattern))
    tokens.push(match[1] ?? match[2] ?? match[3] ?? '');
  const optionsWithValue = new Set([
    '-r',
    '--require',
    '--import',
    '--loader',
    '--experimental-loader',
  ]);
  const firstArgument = executableBaseName(tokens[0] ?? '') === interpreter ? 1 : 0;
  for (let index = firstArgument; index < tokens.length; index += 1) {
    const token = tokens[index] ?? '';
    if (token === '--') continue;
    if (token.startsWith('-')) {
      if (optionsWithValue.has(token)) index += 1;
      if (['-e', '--eval', '-p', '--print'].includes(token)) return undefined;
      continue;
    }
    return token;
  }
  return undefined;
}

function executableBaseName(value: string): string {
  return (
    value
      .split(/[\\/]/u)
      .at(-1)
      ?.toLowerCase()
      .replace(/\.(?:exe|cmd|bat|ps1)$/u, '') ?? ''
  );
}

const WINDOWS_DESCENDANT_SCRIPT = String.raw`
$root = [int]$args[0]
$all = @(Get-CimInstance Win32_Process | Select-Object ProcessId, ParentProcessId, Name, CommandLine)
$known = [System.Collections.Generic.HashSet[int]]::new()
$known.Add($root) | Out-Null
$descendants = @()
do {
  $changed = $false
  foreach ($process in $all) {
    if ($known.Contains([int]$process.ParentProcessId) -and -not $known.Contains([int]$process.ProcessId)) {
      $known.Add([int]$process.ProcessId) | Out-Null
      $descendants += $process
      $changed = $true
    }
  }
} while ($changed)
@($descendants) | ConvertTo-Json -Compress
`;

async function hasWindowsDescendantProcess(rootPid: number): Promise<boolean> {
  const descendants = await readWindowsDescendantProcesses(rootPid);
  return descendants === undefined || descendants.length > 0;
}

/** Reads owned Windows descendants without trusting cached process state. */
async function readWindowsDescendantProcesses(
  rootPid: number,
): Promise<InspectedProcess[] | undefined> {
  try {
    const executable = `${process.env.SystemRoot ?? process.env.WINDIR ?? 'C:\\Windows'}\\System32\\WindowsPowerShell\\v1.0\\powershell.exe`;
    const { stdout } = await execFileAsync(
      executable,
      [
        '-NoLogo',
        '-NoProfile',
        '-NonInteractive',
        '-Command',
        WINDOWS_DESCENDANT_SCRIPT,
        String(rootPid),
      ],
      { timeout: 2_000, windowsHide: true, maxBuffer: 64 * 1024 },
    );
    const parsed: unknown = JSON.parse(stdout.trim() || '[]');
    const rows = Array.isArray(parsed) ? parsed : [parsed];
    return rows.flatMap((row) => {
      if (!row || typeof row !== 'object') return [];
      const value = row as Record<string, unknown>;
      const pid = Number(value.ProcessId);
      const parentPid = Number(value.ParentProcessId);
      const processName = typeof value.Name === 'string' ? value.Name : '';
      const commandLine = typeof value.CommandLine === 'string' ? value.CommandLine : '';
      return Number.isInteger(pid) && Number.isInteger(parentPid) && processName
        ? [{ pid, parentPid, processName, commandLine }]
        : [];
    });
  } catch {
    return undefined;
  }
}

function startUnixOwnershipHelper(processGroupId: number): OwnershipHelper | undefined {
  if (process.platform === 'win32') return undefined;
  const script = [
    'if IFS= read -r message && [ "$message" = released ]; then exit 0; fi',
    'kill -TERM -- "-$1" 2>/dev/null || true',
    'sleep 2',
    'kill -KILL -- "-$1" 2>/dev/null || true',
  ].join('; ');
  const helper = spawnChild(
    '/bin/sh',
    ['-c', script, 'hearth-terminal-owner', String(processGroupId)],
    {
      detached: true,
      stdio: ['pipe', 'pipe', 'pipe'],
    },
  );
  helper.stdout.resume();
  helper.stderr.resume();
  return {
    release(killOwnedProcesses) {
      helper.stdin.end(killOwnedProcesses ? undefined : 'released\n');
      helper.unref();
    },
  };
}

const WINDOWS_JOB_SCRIPT = String.raw`
param([int]$ProcessId)
$source = @'
using System;
using System.Runtime.InteropServices;
public static class HearthTerminalJob {
  [StructLayout(LayoutKind.Sequential)] public struct IO_COUNTERS { public UInt64 ReadOperationCount, WriteOperationCount, OtherOperationCount, ReadTransferCount, WriteTransferCount, OtherTransferCount; }
  [StructLayout(LayoutKind.Sequential)] public struct BASIC_LIMITS { public Int64 PerProcessUserTimeLimit, PerJobUserTimeLimit; public UInt32 LimitFlags; public UIntPtr MinimumWorkingSetSize, MaximumWorkingSetSize; public UInt32 ActiveProcessLimit; public UIntPtr Affinity; public UInt32 PriorityClass, SchedulingClass; }
  [StructLayout(LayoutKind.Sequential)] public struct EXTENDED_LIMITS { public BASIC_LIMITS BasicLimitInformation; public IO_COUNTERS IoInfo; public UIntPtr ProcessMemoryLimit, JobMemoryLimit, PeakProcessMemoryUsed, PeakJobMemoryUsed; }
  [DllImport("kernel32.dll", CharSet=CharSet.Unicode)] static extern IntPtr CreateJobObject(IntPtr attributes, string name);
  [DllImport("kernel32.dll")] static extern bool SetInformationJobObject(IntPtr job, int infoClass, ref EXTENDED_LIMITS info, uint length);
  [DllImport("kernel32.dll")] static extern IntPtr OpenProcess(uint access, bool inherit, int processId);
  [DllImport("kernel32.dll")] static extern bool AssignProcessToJobObject(IntPtr job, IntPtr process);
  [DllImport("kernel32.dll")] public static extern bool CloseHandle(IntPtr handle);
  public static IntPtr Attach(int pid) {
    IntPtr job = CreateJobObject(IntPtr.Zero, null);
    if (job == IntPtr.Zero) throw new System.ComponentModel.Win32Exception();
    EXTENDED_LIMITS limits = new EXTENDED_LIMITS(); limits.BasicLimitInformation.LimitFlags = 0x00002000;
    if (!SetInformationJobObject(job, 9, ref limits, (uint)Marshal.SizeOf(limits))) throw new System.ComponentModel.Win32Exception();
    IntPtr process = OpenProcess(0x0001 | 0x0100, false, pid);
    if (process == IntPtr.Zero) throw new System.ComponentModel.Win32Exception();
    try { if (!AssignProcessToJobObject(job, process)) throw new System.ComponentModel.Win32Exception(); }
    finally { CloseHandle(process); }
    return job;
  }
}
'@
Add-Type -TypeDefinition $source
$job = [HearthTerminalJob]::Attach($ProcessId)
[Console]::Out.WriteLine('READY')
[Console]::Out.Flush()
[Console]::In.ReadLine() | Out-Null
[HearthTerminalJob]::CloseHandle($job) | Out-Null
`;

async function startWindowsJobHelper(processId: number): Promise<OwnershipHelper> {
  const executable = `${process.env.SystemRoot ?? process.env.WINDIR ?? 'C:\\Windows'}\\System32\\WindowsPowerShell\\v1.0\\powershell.exe`;
  const helper = spawnChild(executable, buildWindowsJobHelperArgs(processId), {
    stdio: ['pipe', 'pipe', 'pipe'],
    windowsHide: true,
  });
  let stderr = '';
  helper.stderr.on('data', (chunk) => {
    stderr = `${stderr}${chunk}`.slice(-4_096);
  });
  await new Promise<void>((resolve, reject) => {
    const timeout = setTimeout(
      () => reject(new Error('Windows Job Object helper timed out.')),
      5_000,
    );
    const onData = (chunk: Buffer) => {
      if (!chunk.toString('utf8').includes('READY')) return;
      clearTimeout(timeout);
      helper.stdout.off('data', onData);
      resolve();
    };
    helper.stdout.on('data', onData);
    helper.once('error', (error) => {
      clearTimeout(timeout);
      reject(error);
    });
    helper.once('exit', (code) => {
      clearTimeout(timeout);
      reject(new Error(`Windows Job Object helper exited with ${code}: ${stderr}`));
    });
  });
  helper.stdout.resume();
  helper.stderr.resume();
  return {
    release() {
      helper.stdin.end('close\n');
      helper.unref();
    },
  };
}

/** Builds a fixed PowerShell command whose only dynamic value is the validated root PID. */
export function buildWindowsJobHelperArgs(processId: number): string[] {
  return [
    '-NoLogo',
    '-NoProfile',
    '-NonInteractive',
    '-Command',
    WINDOWS_JOB_SCRIPT,
    '-ProcessId',
    String(processId),
  ];
}

const WSL_LEASE_SCRIPT = [
  'lease="$1"; pidfile="$2"; requested_cwd="$3"',
  'hook_endpoint_file="$4"; hook_token="$5"; hook_spool="$6"',
  'for _ in 1 2 3 4 5 6 7 8 9 10; do [ -e "$lease" ] && break; sleep 1; done',
  '[ -e "$lease" ] || exit 125',
  'case "$requested_cwd" in [A-Za-z]:\\\\*) requested_cwd=$(wslpath -u "$requested_cwd");; esac',
  '[ "$requested_cwd" = "~" ] && requested_cwd="$HOME"',
  'case "$hook_endpoint_file" in ""|/*) ;; *) hook_endpoint_file="$HOME/$hook_endpoint_file";; esac',
  'cd -- "$requested_cwd" 2>/dev/null || cd -- "$HOME"',
  'HEARTH_AGENT_SESSION_ENDPOINT="" HEARTH_AGENT_SESSION_ENDPOINT_FILE="$hook_endpoint_file" HEARTH_AGENT_SESSION_TOKEN="$hook_token" HEARTH_AGENT_SESSION_SPOOL_FILE="$hook_spool" setsid bash -l & root=$!',
  'umask 077; printf "%s\\n" "$root" > "$pidfile"',
  'terminate() { kill -TERM -- "-$root" 2>/dev/null || true; sleep 2; kill -KILL -- "-$root" 2>/dev/null || true; }',
  'trap "terminate; exit 129" HUP INT TERM',
  '( while kill -0 "$root" 2>/dev/null; do',
  '    [ -e "$lease" ] || { terminate; exit 0; }',
  '    now=$(date +%s); modified=$(stat -c %Y "$lease" 2>/dev/null || printf 0)',
  '    [ $((now - modified)) -lt 15 ] || { terminate; exit 0; }',
  '    sleep 1',
  '  done ) & monitor=$!',
  'wait "$root"; status=$?',
  'kill "$monitor" 2>/dev/null || true',
  'rm -f -- "$lease" "$pidfile"',
  'exit "$status"',
].join('\n');

const WSL_HEARTBEAT_SCRIPT = [
  'umask 077; : > "$1"',
  'while IFS= read -r message; do',
  '  if [ "$message" = revoke ]; then rm -f -- "$1"; exit 0; fi',
  '  touch -- "$1"',
  'done',
].join('\n');

/** Builds fixed WSL wrapper argv while keeping distro, lease identity, and cwd out of shell source. */
export function buildWslLaunchArgs(
  distro: string,
  leaseId: string,
  cwd: string,
  environment: Record<string, string> = {},
): { terminal: string[]; heartbeat: string[]; leasePath: string; pidPath: string } {
  const leasePath = `/tmp/hearth-terminal-${leaseId}.lease`;
  const pidPath = `/tmp/hearth-terminal-${leaseId}.pid`;
  return {
    leasePath,
    pidPath,
    terminal: [
      '-d',
      distro,
      '--',
      'sh',
      '-c',
      WSL_LEASE_SCRIPT,
      'hearth-wsl-terminal',
      leasePath,
      pidPath,
      cwd,
      environment.HEARTH_AGENT_SESSION_ENDPOINT_FILE ?? '',
      environment.HEARTH_AGENT_SESSION_TOKEN ?? '',
      environment.HEARTH_AGENT_SESSION_SPOOL_FILE ?? '',
    ],
    heartbeat: [
      '-d',
      distro,
      '--',
      'sh',
      '-c',
      WSL_HEARTBEAT_SCRIPT,
      'hearth-wsl-heartbeat',
      leasePath,
    ],
  };
}

function startWslLeaseHelper(executable: string, heartbeatArgs: string[]): OwnershipHelper {
  const heartbeat = spawnChild(executable, heartbeatArgs, {
    stdio: ['pipe', 'pipe', 'pipe'],
    windowsHide: true,
  });
  heartbeat.stdout.resume();
  heartbeat.stderr.resume();
  heartbeat.on('error', () => {
    /* Lease expiry remains the cleanup fallback. */
  });
  const timer = setInterval(() => {
    if (heartbeat.stdin.writable) heartbeat.stdin.write('renew\n');
  }, 5_000);
  timer.unref?.();
  return {
    release(killOwnedProcesses) {
      clearInterval(timer);
      heartbeat.stdin.end(killOwnedProcesses ? 'revoke\n' : undefined);
      heartbeat.unref();
    },
  };
}

async function readWslRootPid(
  executable: string,
  distro: string,
  pidPath: string,
): Promise<number> {
  for (let attempt = 0; attempt < 20; attempt += 1) {
    try {
      const { stdout } = await execFileAsync(executable, ['-d', distro, '--', 'cat', pidPath], {
        timeout: 1_000,
        windowsHide: true,
      });
      const pid = Number(stdout.trim());
      if (Number.isInteger(pid) && pid > 0) return pid;
    } catch {
      /* The fixed wrapper may still be starting. */
    }
    await new Promise<void>((resolve) => setTimeout(resolve, 100));
  }
  throw new HearthRuntimeError(
    'TERMINAL_SPAWN_FAILED',
    'WSL ownership helper did not report its Linux root PID.',
    true,
  );
}

/** Ordinary shells inherit the host; Provider PTYs receive a complete, instance-owned environment. */
export function terminalEnvironment(
  extra?: Record<string, string>,
  replaceEnvironment = false,
): Record<string, string> {
  const environment: Record<string, string> = {};
  if (!replaceEnvironment)
    for (const [key, value] of Object.entries(process.env))
      if (value !== undefined) environment[key] = value;
  Object.assign(environment, extra);
  environment.TERM = environment.TERM || 'xterm-256color';
  environment.COLORTERM = environment.COLORTERM || 'truecolor';
  return environment;
}

function spawnPty(
  file: string,
  args: string[],
  input: TerminalCreateParams,
  cwd: string,
  environment?: Record<string, string>,
  replaceEnvironment = false,
): NodePty.IPty {
  try {
    return pty.spawn(file, args, {
      name: 'xterm-256color',
      cols: input.cols,
      rows: input.rows,
      cwd,
      env: terminalEnvironment(environment, replaceEnvironment),
      ...(process.platform === 'win32' ? { useConpty: true } : {}),
    });
  } catch (error) {
    throw new HearthRuntimeError(
      'TERMINAL_SPAWN_FAILED',
      `Cannot start terminal process: ${error instanceof Error ? error.message : String(error)}`,
      true,
    );
  }
}

export class LocalExecutionTargetAdapter implements ExecutionTargetAdapter {
  readonly kind = 'local' as const;

  constructor(private readonly runnerDirectory?: string) {}

  async spawn(
    input: TerminalCreateParams,
    cwd: string,
    options?: TerminalSpawnOptions,
  ): Promise<TerminalProcessHandle> {
    const file =
      process.platform === 'win32'
        ? options?.environment?.COMSPEC || process.env.COMSPEC || 'cmd.exe'
        : options?.environment?.SHELL || process.env.SHELL || '/bin/zsh';
    const shellLaunch = this.runnerDirectory
      ? prepareLocalShellLaunch(
          file,
          join(this.runnerDirectory, 'shell-integration'),
          options?.environment,
        )
      : {
          kind: 'unknown' as const,
          args: process.platform === 'win32' ? [] : ['-l'],
          environment: {},
          commandMarkers: false,
          integrationRoot: '',
          continuationValue: '',
          originalZdotdirPresent: false,
        };
    const agentLaunch = options?.agentLaunch;
    const runnerPath =
      agentLaunch && this.runnerDirectory
        ? process.platform === 'win32'
          ? ensureWindowsAgentRunner(this.runnerDirectory)
          : ensurePosixAgentRunner(this.runnerDirectory)
        : undefined;
    const agentStatePath =
      agentLaunch && this.runnerDirectory
        ? join(this.runnerDirectory, `agent-launch-state-${randomUUID()}`)
        : undefined;
    const agentReadyPath =
      agentLaunch && this.runnerDirectory
        ? join(this.runnerDirectory, `agent-launch-ready-${randomUUID()}`)
        : undefined;
    const launchFile =
      agentLaunch && runnerPath
        ? process.platform === 'win32'
          ? 'powershell.exe'
          : '/bin/sh'
        : file;
    const args =
      agentLaunch && runnerPath && agentStatePath && agentReadyPath
        ? process.platform === 'win32'
          ? [
              '-NoLogo',
              '-NoProfile',
              '-ExecutionPolicy',
              'Bypass',
              '-File',
              runnerPath,
              agentStatePath,
              agentReadyPath,
              file,
              shellLaunch.kind,
              shellLaunch.continuationValue,
              agentLaunch.executable,
              ...agentLaunch.args,
            ]
          : [
              runnerPath,
              agentStatePath,
              agentReadyPath,
              file,
              shellLaunch.kind,
              shellLaunch.integrationRoot,
              shellLaunch.originalZdotdirPresent ? '1' : '0',
              shellLaunch.continuationValue,
              agentLaunch.executable,
              ...agentLaunch.args,
            ]
        : shellLaunch.args;
    const environment = agentLaunch
      ? options?.environment
      : { ...options?.environment, ...shellLaunch.environment };
    const child = spawnPty(launchFile, args, input, cwd, environment, options?.replaceEnvironment);
    if (process.platform === 'win32') {
      try {
        const helper = await startWindowsJobHelper(child.pid);
        return new NodePtyHandle(
          child,
          input.target,
          { kind: 'windows-job', id: `job:${child.pid}:${randomUUID()}` },
          agentLaunch?.agent ?? basename(file),
          basename(file),
          shellLaunch.commandMarkers,
          cwd,
          false,
          helper,
          agentStatePath,
          agentReadyPath,
        );
      } catch (error) {
        try {
          child.kill();
        } catch {
          /* Failed ownership setup still closes the ConPTY root. */
        }
        throw new HearthRuntimeError(
          'TERMINAL_TARGET_UNAVAILABLE',
          `Cannot establish Windows Job Object ownership: ${error instanceof Error ? error.message : String(error)}`,
          true,
        );
      }
    }
    return new NodePtyHandle(
      child,
      input.target,
      { kind: 'process-group', id: child.pid },
      agentLaunch?.agent ?? basename(file),
      basename(file),
      shellLaunch.commandMarkers,
      cwd,
      true,
      undefined,
      agentStatePath,
      agentReadyPath,
    );
  }
}

/** Creates the Windows launcher that returns to the configured shell after the Agent exits. */
function ensureWindowsAgentRunner(directory: string): string {
  mkdirSync(directory, { recursive: true });
  const path = join(directory, 'agent-launch-runner.ps1');
  const source = [
    'param(',
    '  [Parameter(Mandatory=$true)][string]$StatePath,',
    '  [Parameter(Mandatory=$true)][string]$ReadyPath,',
    '  [Parameter(Mandatory=$true)][string]$LoginShell,',
    '  [Parameter(Mandatory=$true)][string]$ShellKind,',
    '  [Parameter(Mandatory=$true)][string]$ShellBootstrap,',
    '  [Parameter(Mandatory=$true)][string]$Executable,',
    '  [Parameter(ValueFromRemainingArguments=$true)][string[]]$AgentArgs',
    ')',
    'while (-not (Test-Path -LiteralPath $ReadyPath)) { Start-Sleep -Milliseconds 10 }',
    'Remove-Item -LiteralPath $ReadyPath -Force -ErrorAction SilentlyContinue',
    "Set-Content -LiteralPath $StatePath -Value 'agent' -NoNewline",
    '$originalMcpConfig = $env:OPENCODE_CONFIG_CONTENT',
    'if ($env:HEARTH_TERMINAL_MCP_CONFIG) { $env:OPENCODE_CONFIG_CONTENT = $env:HEARTH_TERMINAL_MCP_CONFIG }',
    'Remove-Item Env:HEARTH_TERMINAL_MCP_CONFIG -ErrorAction SilentlyContinue',
    '& $Executable @AgentArgs',
    '$status = $LASTEXITCODE',
    '$env:OPENCODE_CONFIG_CONTENT = $originalMcpConfig',
    '$originalMcpConfig = $null',
    "Set-Content -LiteralPath $StatePath -Value 'shell' -NoNewline",
    '[Console]::Write("`r`n$([char]27)[2m── agent process ended ($status); starting login shell ──$([char]27)[0m`r`n")',
    'if ($ShellKind -eq "powershell") {',
    '  & $LoginShell -NoLogo -NoExit -EncodedCommand $ShellBootstrap',
    '} elseif ($ShellKind -eq "cmd") {',
    '  $env:PROMPT = $ShellBootstrap',
    '  & $LoginShell',
    '} else {',
    '  & $LoginShell',
    '}',
    'exit $LASTEXITCODE',
    '',
  ].join('\r\n');
  try {
    if (!existsSync(path) || readRunner(path) !== source)
      writeFileSync(path, source, { mode: 0o600 });
  } catch (error) {
    throw new HearthRuntimeError(
      'TERMINAL_TARGET_UNAVAILABLE',
      `Cannot prepare the Windows agent launcher: ${error instanceof Error ? error.message : String(error)}`,
      true,
    );
  }
  return path;
}

export function ensurePosixAgentRunner(directory: string): string {
  mkdirSync(directory, { recursive: true });
  const path = join(directory, 'agent-launch-runner.sh');
  const source = [
    '#!/bin/sh',
    'state_path="$1"',
    'ready_path="$2"',
    'login_shell="$3"',
    'shell_kind="$4"',
    'integration_root="$5"',
    'original_zdotdir_present="$6"',
    'continuation_value="$7"',
    'shift 7',
    'umask 077',
    'while [ ! -f "$ready_path" ]; do sleep 0.01; done',
    'rm -f "$ready_path"',
    'printf "agent\\n" > "$state_path"',
    '(',
    '  if [ -n "$HEARTH_TERMINAL_MCP_CONFIG" ]; then',
    '    export OPENCODE_CONFIG_CONTENT="$HEARTH_TERMINAL_MCP_CONFIG"',
    '  fi',
    '  unset HEARTH_TERMINAL_MCP_CONFIG',
    '  exec "$@"',
    ')',
    'status=$?',
    'unset HEARTH_TERMINAL_MCP_CONFIG',
    'printf "shell\\n" > "$state_path"',
    'printf "\\033]133;D;%s\\007" "$status"',
    'printf "\\r\\n\\033[2m── agent process ended (%s); starting login shell ──\\033[0m\\r\\n" "$status"',
    'case "$shell_kind" in',
    '  zsh)',
    '    HEARTH_ORIGINAL_ZDOTDIR_PRESENT="$original_zdotdir_present" HEARTH_ORIGINAL_ZDOTDIR="$continuation_value" ZDOTDIR="$integration_root/zsh" exec "$login_shell" -l',
    '    ;;',
    '  bash)',
    '    exec "$login_shell" --rcfile "$integration_root/bash/rcfile" -i',
    '    ;;',
    '  fish)',
    '    HEARTH_FISH_INTEGRATION_PATH="$continuation_value" exec "$login_shell" -l -C \'source "$HEARTH_FISH_INTEGRATION_PATH"; set -e HEARTH_FISH_INTEGRATION_PATH\'',
    '    ;;',
    '  *)',
    '    exec "$login_shell" -l',
    '    ;;',
    'esac',
    '',
  ].join('\n');
  try {
    if (!existsSync(path) || readRunner(path) !== source)
      writeFileSync(path, source, { mode: 0o600 });
  } catch (error) {
    throw new HearthRuntimeError(
      'TERMINAL_TARGET_UNAVAILABLE',
      `Cannot prepare the Agent launcher: ${error instanceof Error ? error.message : String(error)}`,
      true,
    );
  }
  return path;
}

function readAgentRunnerState(path: string): 'agent' | 'shell' | undefined {
  try {
    const state = readFileSync(path, 'utf8').trim();
    return state === 'agent' || state === 'shell' ? state : undefined;
  } catch {
    return undefined;
  }
}

function readRunner(path: string): string {
  return readFileSync(path, 'utf8');
}

export class WslExecutionTargetAdapter implements ExecutionTargetAdapter {
  readonly kind = 'wsl' as const;

  async spawn(
    input: TerminalCreateParams,
    cwd: string,
    options?: TerminalSpawnOptions,
  ): Promise<TerminalProcessHandle> {
    if (process.platform !== 'win32' || input.target.kind !== 'wsl')
      throw new HearthRuntimeError(
        'TERMINAL_TARGET_UNAVAILABLE',
        'WSL is only available on Windows.',
        true,
      );
    const executable = `${process.env.WINDIR ?? 'C:\\Windows'}\\System32\\wsl.exe`;
    try {
      accessSync(executable, constants.X_OK);
    } catch {
      throw new HearthRuntimeError('TERMINAL_TARGET_UNAVAILABLE', 'wsl.exe is unavailable.', true);
    }
    const leaseId = randomUUID();
    const incarnation = randomUUID();
    const args = buildWslLaunchArgs(input.target.distro, leaseId, cwd, options?.environment);
    const ownershipHelper = startWslLeaseHelper(executable, args.heartbeat);
    let child: NodePty.IPty | undefined;
    try {
      child = spawnPty(executable, args.terminal, input, homedir(), options?.environment);
      const rootPid = await readWslRootPid(executable, input.target.distro, args.pidPath);
      return new NodePtyHandle(
        child,
        input.target,
        {
          kind: 'wsl-scope',
          distro: input.target.distro,
          rootPid,
          incarnation,
          leaseId,
        },
        'wsl',
        'wsl',
        false,
        cwd,
        false,
        ownershipHelper,
      );
    } catch (error) {
      ownershipHelper.release(true);
      try {
        child?.kill();
      } catch {
        /* Spawn failure owns best-effort cleanup. */
      }
      throw error;
    }
  }
}

export class SystemOpenSshExecutionTargetAdapter implements ExecutionTargetAdapter {
  readonly kind = 'ssh' as const;

  constructor(private readonly targets: SshTargetManager) {}

  async spawn(
    input: TerminalCreateParams,
    _cwd: string,
    options?: TerminalSpawnOptions,
  ): Promise<TerminalProcessHandle> {
    if (input.target.kind !== 'ssh')
      throw new HearthRuntimeError('TERMINAL_TARGET_UNAVAILABLE', 'SSH target is invalid.');
    const target = await this.targets.executionTarget(input.target.connectionProfileId);
    const executable = findSystemSsh();
    if (!executable)
      throw new HearthRuntimeError(
        'SSH_CLIENT_UNAVAILABLE',
        'System OpenSSH client is unavailable.',
      );
    const child = spawnPty(
      executable,
      buildSystemSshArgs(target),
      input,
      homedir(),
      options?.environment,
    );
    const identity = { pid: child.pid, creationTime: Date.now() };
    if (process.platform === 'win32') {
      try {
        const helper = await startWindowsJobHelper(child.pid);
        return new NodePtyHandle(
          child,
          input.target,
          { kind: 'ssh-transport', localProcess: identity },
          'ssh',
          'ssh',
          false,
          _cwd,
          false,
          helper,
        );
      } catch (error) {
        try {
          child.kill();
        } catch {
          /* Failed ownership setup still closes the SSH transport. */
        }
        throw new HearthRuntimeError(
          'TERMINAL_TARGET_UNAVAILABLE',
          `Cannot establish Windows SSH transport ownership: ${error instanceof Error ? error.message : String(error)}`,
          true,
        );
      }
    }
    return new NodePtyHandle(
      child,
      input.target,
      { kind: 'ssh-transport', localProcess: identity },
      'ssh',
      'ssh',
      false,
      _cwd,
      true,
    );
  }
}

export function inferTerminalExit(
  target: TerminalExecutionTarget,
  code: number,
  signal?: number,
): TerminalExit {
  return {
    code,
    ...(signal !== undefined ? { signal: String(signal) } : {}),
    reason: code === 255 && target.kind === 'ssh' ? 'transport-lost' : 'process-exited',
    ...(target.kind === 'ssh' ? { remoteVerdict: code === 255 ? 'unverifiable' : 'exited' } : {}),
  };
}
