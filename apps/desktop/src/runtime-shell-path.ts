import { execFile } from 'node:child_process';
import { isAbsolute } from 'node:path';
import { promisify } from 'node:util';

const execFileAsync = promisify(execFile);
const PATH_MARKER = '__HEARTH_LOGIN_SHELL_PATH__';

export interface RuntimeShellPathOptions {
  platform?: NodeJS.Platform;
  environment?: NodeJS.ProcessEnv;
  runShell?: (shell: string, args: string[], environment: NodeJS.ProcessEnv) => Promise<string>;
}

async function runLoginShell(
  shell: string,
  args: string[],
  environment: NodeJS.ProcessEnv,
): Promise<string> {
  const { stdout } = await execFileAsync(shell, args, {
    encoding: 'utf8',
    env: environment,
    maxBuffer: 64 * 1024,
    timeout: 5_000,
  });
  return stdout;
}

/** Resolves the PATH seen by the user's interactive login shell for a GUI-launched Runtime. */
export async function resolveRuntimeShellPath(
  options: RuntimeShellPathOptions = {},
): Promise<string | undefined> {
  const platform = options.platform ?? process.platform;
  const environment = options.environment ?? process.env;
  const inheritedPath = environment.PATH;
  if (platform === 'win32') return inheritedPath;

  const defaultShell = platform === 'darwin' ? '/bin/zsh' : '/bin/sh';
  const configuredShell = environment.SHELL?.trim();
  const shell = configuredShell && isAbsolute(configuredShell) ? configuredShell : defaultShell;
  const script = `/usr/bin/printf '${PATH_MARKER}%s\\0' "$PATH"`;

  try {
    const stdout = await (options.runShell ?? runLoginShell)(
      shell,
      ['-l', '-i', '-c', script],
      environment,
    );
    const markerIndex = stdout.lastIndexOf(PATH_MARKER);
    if (markerIndex < 0) return inheritedPath;
    const valueStart = markerIndex + PATH_MARKER.length;
    const valueEnd = stdout.indexOf('\0', valueStart);
    if (valueEnd < 0) return inheritedPath;
    const resolvedPath = stdout.slice(valueStart, valueEnd);
    if (!resolvedPath || /[\u0000-\u001f\u007f]/u.test(resolvedPath)) return inheritedPath;
    return resolvedPath;
  } catch {
    return inheritedPath;
  }
}
