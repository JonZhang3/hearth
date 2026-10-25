import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';

/** Missing or corrupt metadata schedules a new check instead of disabling updates. */
export function readLastUpdateCheck(file: string): number | null {
  try {
    const value: unknown = JSON.parse(readFileSync(file, 'utf8')).lastCheckedAt;
    return typeof value === 'number' && Number.isFinite(value) && value >= 0 && value <= Date.now()
      ? value
      : null;
  } catch {
    return null;
  }
}
export function writeLastUpdateCheck(file: string, lastCheckedAt: number): void {
  const temporary = `${file}.tmp`;
  mkdirSync(dirname(file), { recursive: true });
  try {
    writeFileSync(temporary, JSON.stringify({ lastCheckedAt }), { mode: 0o600 });
    renameSync(temporary, file);
  } finally {
    rmSync(temporary, { force: true });
  }
}
