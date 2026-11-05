import { access, readFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { resolveProviderExecutable } from '../provider-command.ts';

/** Resolve only the selected executable's installation. Never search Hearth's dependencies. */
export async function resolvePiInstallation(
  binary: string,
  env: NodeJS.ProcessEnv,
  cwd = process.cwd(),
): Promise<string> {
  const selected = await resolveProviderExecutable(binary, env, cwd);
  const executable = selected?.realPath;
  if (!executable) throw new Error(`Pi CLI executable is unavailable: ${binary}`);
  let directory = dirname(executable);
  // npm's Windows shim points to the adjacent installation, without a global fallback.
  if (/\.(?:cmd|bat)$/i.test(executable))
    directory = join(directory, 'node_modules', '@earendil-works', 'pi-coding-agent');
  for (;;) {
    const manifest = await readFile(join(directory, 'package.json'), 'utf8')
      .then((text) => JSON.parse(text))
      .catch(() => undefined);
    if (manifest?.name === '@earendil-works/pi-coding-agent') {
      const version = /^(\d+)\.(\d+)\.(\d+)/.exec(String(manifest.version));
      if (
        !version ||
        Number(version[1]) < 1 ||
        (Number(version[1]) === 1 && Number(version[2]) < 2)
      )
        throw new Error(
          `Pi CLI ${manifest.version} lacks the required bridge API. Upgrade the selected installation to Pi 1.2.0 or newer.`,
        );
      for (const path of [
        'dist/index.js',
        'dist/core/session-manager.js',
        'dist/core/auth-storage.js',
        'dist/extensions/mcp/config.js',
        'dist/extensions/mcp/index.js',
        'dist/extensions/mcp/oauth.js',
      ]) {
        try {
          await access(join(directory, path));
        } catch {
          throw new Error(
            `Selected Pi CLI is missing ${path}. Reinstall or upgrade this CLI installation.`,
          );
        }
      }
      return directory;
    }
    const parent = dirname(directory);
    if (parent === directory) break;
    directory = parent;
  }
  throw new Error(
    'Cannot resolve the selected Pi CLI installation and extension modules. Upgrade or select a supported npm Pi CLI installation.',
  );
}
