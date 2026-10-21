import { statSync, realpathSync } from 'node:fs';
import { createRequire } from 'node:module';
import { basename, dirname, extname, join, resolve } from 'node:path';

function isFile(path: string): boolean {
  try {
    return statSync(path).isFile();
  } catch {
    return false;
  }
}

/** npm's Windows shims require cmd.exe; use Codex's native binary to preserve argv and ownership. */
export function resolveCodexBinary(
  binaryPath: string,
  cwd: string,
  environment: NodeJS.ProcessEnv,
): string {
  if (process.platform !== 'win32') return binaryPath;
  const env = (name: string) =>
    Object.entries(environment).find(([key]) => key.toUpperCase() === name)?.[1];
  const extensions = extname(binaryPath)
    ? ['']
    : (env('PATHEXT') ?? '.COM;.EXE;.BAT;.CMD').split(';');
  const directories = /[\\/]/.test(binaryPath)
    ? [cwd]
    : [cwd, ...(env('PATH') ?? '').split(';').filter(Boolean)];
  let executable: string | undefined;
  for (const directory of directories) {
    executable = extensions
      .map((extension) => resolve(cwd, directory, `${binaryPath}${extension}`))
      .find(isFile);
    if (executable) break;
  }
  if (!executable) return binaryPath;
  if (!/^codex\.(?:cmd|bat|ps1)$/i.test(basename(executable))) return executable;

  try {
    const manifest = realpathSync(createRequire(executable).resolve('@openai/codex/package.json'));
    const packageRoot = dirname(manifest);
    let vendorRoot = join(packageRoot, 'vendor');
    try {
      vendorRoot = join(
        dirname(
          createRequire(manifest).resolve(`@openai/codex-win32-${process.arch}/package.json`),
        ),
        'vendor',
      );
    } catch {
      // Older installs bundle the vendor directory inside @openai/codex itself.
    }
    const target = process.arch === 'arm64' ? 'aarch64' : 'x86_64';
    const targetRoot = join(vendorRoot, `${target}-pc-windows-msvc`);
    // Codex changed its vendor layout from codex/ to bin/.
    for (const directory of ['bin', 'codex']) {
      const native = join(targetRoot, directory, 'codex.exe');
      if (isFile(native)) return native;
    }
  } catch {
    // Preserve the configured command's normal failure for non-npm/custom installations.
  }
  return executable;
}
