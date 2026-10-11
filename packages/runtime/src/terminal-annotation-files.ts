import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdtemp, readdir, rm, stat, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { basename, dirname, join } from 'node:path';
import type { TerminalExecutionTarget } from '@hearth/contracts';
import { buildSystemSshArgs, findSystemSsh } from './ssh-config.ts';
import type { SshTargetManager } from './ssh-target-manager.ts';

const PNG_SIGNATURE = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);

function decodePng(dataUrl: string): Buffer {
  const data = Buffer.from(dataUrl.slice('data:image/png;base64,'.length), 'base64');
  if (!data.subarray(0, 8).equals(PNG_SIGNATURE) || data.length > 10 * 1024 * 1024)
    throw new Error('Browser annotation screenshot is not a valid PNG.');
  return data;
}

function runWithInput(file: string, args: string[], input: Buffer): Promise<string> {
  return new Promise((resolve, reject) => {
    const child = spawn(file, args, { stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
    let stdout = '';
    let stderr = '';
    const timer = setTimeout(() => child.kill(), 30_000);
    child.stdout.on('data', (chunk: Buffer) => {
      stdout += chunk.toString('utf8').slice(0, 4096);
    });
    child.stderr.on('data', (chunk: Buffer) => {
      stderr += chunk.toString('utf8').slice(0, 4096);
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.on('close', (code) => {
      clearTimeout(timer);
      if (code === 0) resolve(stdout.trim());
      else reject(new Error(stderr.trim() || 'Could not write the Browser annotation screenshot.'));
    });
    child.stdin.on('error', () => undefined);
    child.stdin.end(input);
  });
}

async function runRemote(
  target: Exclude<TerminalExecutionTarget, { kind: 'local' }>,
  script: string,
  input: Buffer,
  sshTargets: SshTargetManager,
): Promise<string> {
  if (target.kind === 'wsl') {
    const executable = `${process.env.WINDIR ?? 'C:\\Windows'}\\System32\\wsl.exe`;
    return runWithInput(executable, ['-d', target.distro, '--', 'sh', '-c', script], input);
  }
  const executable = findSystemSsh();
  if (!executable) throw new Error('System SSH client is unavailable.');
  const profile = await sshTargets.executionTarget(target.connectionProfileId);
  const args = buildSystemSshArgs(profile).filter((arg) => arg !== '-tt');
  const quotedScript = `'${script.replaceAll("'", "'\\''")}'`;
  return runWithInput(
    executable,
    ['-T', '-o', 'BatchMode=yes', ...args, `sh -c ${quotedScript}`],
    input,
  );
}

async function pruneLocalScreenshots(): Promise<void> {
  const root = tmpdir();
  for (const name of await readdir(root)) {
    if (!name.startsWith('hearth-browser-annotations-')) continue;
    const directory = join(root, name);
    try {
      if (Date.now() - (await stat(directory)).mtimeMs > 7 * 24 * 60 * 60 * 1000)
        await rm(directory, { recursive: true, force: true });
    } catch {
      /* A concurrent cleanup may have removed the directory. */
    }
  }
}

/** Places PNGs where the terminal's execution target can read them. */
export async function stageTerminalAnnotationScreenshots(
  target: TerminalExecutionTarget,
  screenshots: readonly string[],
  sshTargets: SshTargetManager,
): Promise<string[]> {
  const images = screenshots.map(decodePng);
  const batch = randomUUID();
  if (target.kind === 'local') {
    await pruneLocalScreenshots();
    const root = await mkdtemp(join(tmpdir(), 'hearth-browser-annotations-'));
    try {
      return await Promise.all(
        images.map(async (image, index) => {
          const file = join(root, `${index + 1}.png`);
          await writeFile(file, image, { mode: 0o600 });
          return file;
        }),
      );
    } catch (error) {
      await rm(root, { recursive: true, force: true });
      throw error;
    }
  }
  const root = `$HOME/.cache/hearth/browser-annotations/${batch}`;
  const paths: string[] = [];
  try {
    for (const [index, image] of images.entries()) {
      const script = `umask 077; base="$HOME/.cache/hearth/browser-annotations"; mkdir -p "$base" || exit 1; ${index === 0 ? 'find "$base" -mindepth 1 -maxdepth 1 -type d -mtime +7 -exec rm -rf -- {} + 2>/dev/null || true;' : ''} dir="${root}"; mkdir -p "$dir" || exit 1; file="$dir/${index + 1}.png"; cat > "$file" || exit 1; printf '%s' "$file"`;
      const result = await runRemote(target, script, image, sshTargets);
      const path = result.split(/\r?\n/).at(-1) ?? '';
      if (!path.startsWith('/') || /[\u0000-\u001f\u007f]/.test(path))
        throw new Error('Screenshot path could not be verified.');
      paths.push(path);
    }
  } catch (error) {
    await runRemote(target, `rm -rf -- "${root}"`, Buffer.alloc(0), sshTargets).catch(
      () => undefined,
    );
    throw error;
  }
  return paths;
}

/** Removes a staged batch when the agent changes before the paste is accepted. */
export async function removeTerminalAnnotationScreenshots(
  target: TerminalExecutionTarget,
  paths: readonly string[],
  sshTargets: SshTargetManager,
): Promise<void> {
  const first = paths[0];
  if (!first) return;
  if (target.kind === 'local') {
    const directory = dirname(first);
    if (
      dirname(directory) === tmpdir() &&
      basename(directory).startsWith('hearth-browser-annotations-')
    )
      await rm(directory, { recursive: true, force: true });
    return;
  }
  const batch = /\/browser-annotations\/([0-9a-f-]{36})\/1\.png$/i.exec(first)?.[1];
  if (batch)
    await runRemote(
      target,
      `rm -rf -- "$HOME/.cache/hearth/browser-annotations/${batch}"`,
      Buffer.alloc(0),
      sshTargets,
    );
}
