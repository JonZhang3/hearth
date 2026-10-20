import { realpath, stat } from 'node:fs/promises';
import { ScriptWorkingDirectorySchema } from '@hearth/contracts';
import { assertContainedPath, resolveContainedPath } from './workspace-path.ts';
import { HearthRuntimeError } from './errors.ts';

/** Resolve on the execution host immediately before PTY creation, including symlink checks. */
export async function resolveScriptWorkingDirectory(
  workspacePath: string | undefined,
  directory: string,
): Promise<string> {
  try {
    if (!workspacePath) throw new Error('Workspace unavailable');
    const relative = ScriptWorkingDirectorySchema.parse(directory);
    const root = await realpath(workspacePath);
    const cwd = await realpath(resolveContainedPath(root, relative));
    assertContainedPath(root, cwd);
    if (!(await stat(cwd)).isDirectory()) throw new Error('Not a directory');
    return cwd;
  } catch {
    throw new HearthRuntimeError(
      'TERMINAL_CWD_UNAVAILABLE',
      'The command working directory is unavailable or outside the Workspace.',
    );
  }
}
