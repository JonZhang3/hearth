import { randomUUID } from 'node:crypto';
import { open, readFile, rm, stat } from 'node:fs/promises';

function alive(pid: unknown): boolean {
  if (!Number.isSafeInteger(pid) || (pid as number) < 1) return false;
  try {
    process.kill(pid as number, 0);
    return true;
  } catch (error) {
    return (error as NodeJS.ErrnoException).code !== 'ESRCH';
  }
}

/** Recovers dead owners without expiring a live startup or signaling any process. */
export async function acquireRelayStartupLock(path: string) {
  const id = randomUUID();
  try {
    const file = await open(path, 'wx', 0o600);
    const owner = {
      id,
      pid: process.pid,
      startedAt: Date.now(),
      daemonPid: undefined as number | undefined,
    };
    try {
      await file.writeFile(JSON.stringify(owner));
    } catch (error) {
      await file.close();
      await rm(path, { force: true });
      throw error;
    }
    return {
      async setDaemon(pid: number) {
        owner.daemonPid = pid;
        await file.truncate(0);
        await file.write(JSON.stringify(owner), 0, 'utf8');
      },
      async release() {
        await file.close();
        try {
          if (JSON.parse(await readFile(path, 'utf8')).id === id) await rm(path, { force: true });
        } catch {
          /* Another owner or a crash recovery already removed this lease. */
        }
      },
    };
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'EEXIST') throw error;
    try {
      const bytes = await readFile(path, 'utf8');
      const info = await stat(path);
      let dead = false;
      try {
        const owner = JSON.parse(bytes);
        dead = !alive(owner.pid) && !alive(owner.daemonPid);
      } catch {
        dead = Date.now() - info.mtimeMs > 30_000;
      }
      // Never remove a freshly replaced or partially written lease.
      if (dead && (await readFile(path, 'utf8')) === bytes && (await stat(path)).ino === info.ino)
        await rm(path, { force: true });
    } catch {
      /* Retry the acquisition after another bridge changes the lease. */
    }
    return undefined;
  }
}
