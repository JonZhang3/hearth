import { spawn } from 'cross-spawn';
import { constants } from 'node:fs';
import { access, readFile, realpath } from 'node:fs/promises';
import { basename, delimiter, dirname, extname, join, resolve } from 'node:path';

/** Launch npm entrypoints directly so long-lived processes retain a real process handle. */
export async function resolveProviderLaunch(
  command: string,
  packageName: string,
  environment: NodeJS.ProcessEnv,
  cwd = process.cwd(),
): Promise<{ command: string; args: string[] }> {
  const fallback = { command, args: [] as string[] };
  if (process.platform !== 'win32') return fallback;
  const selected = await resolveProviderExecutable(command, environment, cwd);
  if (!selected || !/\.(cmd|bat)$/i.test(selected.resolvedPath)) return fallback;
  const directory = dirname(selected.resolvedPath);
  const root = join(directory, 'node_modules', ...packageName.split('/'));
  const manifest = await readFile(join(root, 'package.json'), 'utf8')
    .then(JSON.parse)
    .catch(() => null);
  if (manifest?.name !== packageName) return fallback;
  const bin =
    typeof manifest.bin === 'string'
      ? manifest.bin
      : manifest.bin?.[basename(selected.resolvedPath, extname(selected.resolvedPath))];
  if (typeof bin !== 'string') return fallback;
  const entry = resolve(root, bin);
  await access(entry);
  const node =
    (await resolveProviderExecutable(join(directory, 'node.exe'), environment, cwd)) ??
    (await resolveProviderExecutable('node', environment, cwd));
  if (!node) throw new Error('Node.js is required to run the selected npm CLI installation.');
  return { command: node.resolvedPath, args: [entry] };
}

/** Resolves the selected command using the platform's PATH and executable extensions. */
export async function resolveProviderExecutable(
  command: string,
  environment: NodeJS.ProcessEnv,
  cwd = process.cwd(),
): Promise<{ resolvedPath: string; realPath: string } | null> {
  const env = (name: string) =>
    process.platform === 'win32'
      ? Object.entries(environment).find(([key]) => key.toUpperCase() === name)?.[1]
      : environment[name];
  const extensions =
    process.platform === 'win32' && !extname(command)
      ? [...(env('PATHEXT') ?? '.COM;.EXE;.BAT;.CMD').split(';'), '']
      : [''];
  const directories = /[\\/]/.test(command)
    ? [cwd]
    : (env('PATH') ?? '').split(delimiter).filter(Boolean);
  for (const directory of directories) {
    for (const extension of extensions) {
      const resolvedPath = resolve(cwd, directory.replace(/^"|"$/g, ''), command + extension);
      try {
        await access(resolvedPath, process.platform === 'win32' ? constants.F_OK : constants.X_OK);
        return { resolvedPath, realPath: await realpath(resolvedPath) };
      } catch {
        /* Continue through the selected PATH. */
      }
    }
  }
  return null;
}

/** Runs maintenance/probes with Windows shim support and bounded captured output. */
export function execProviderCommand(
  command: string,
  args: readonly string[],
  options: { env: NodeJS.ProcessEnv; timeout: number; maxBuffer: number; windowsHide: boolean },
): Promise<{ stdout: string; stderr: string }> {
  return new Promise((resolveResult, reject) => {
    const child = spawn(command, args, { ...options, stdio: ['ignore', 'pipe', 'pipe'] });
    const stdout: Buffer[] = [];
    const stderr: Buffer[] = [];
    const sizes = { stdout: 0, stderr: 0 };
    let failure: Error | undefined;
    for (const [name, stream, chunks] of [
      ['stdout', child.stdout, stdout],
      ['stderr', child.stderr, stderr],
    ] as const) {
      stream.on('data', (chunk: Buffer) => {
        sizes[name] += chunk.length;
        if (sizes[name] > options.maxBuffer) {
          failure ??= new Error(`Provider command ${name} exceeded the output limit.`);
          child.kill();
        } else chunks.push(chunk);
      });
    }
    child.once('error', reject);
    child.once('close', (code, signal) => {
      const output = {
        stdout: Buffer.concat(stdout).toString(),
        stderr: Buffer.concat(stderr).toString(),
      };
      if (failure || code !== 0)
        reject(
          Object.assign(failure ?? new Error(`${command} exited with ${signal ?? code}.`), output),
        );
      else resolveResult(output);
    });
  });
}
