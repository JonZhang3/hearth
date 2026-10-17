import { mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { PowerPreferencesSchema, type PowerPreferences } from '@hearth/contracts';

export const DEFAULT_POWER_PREFERENCES: PowerPreferences = {
  preventSleep: false,
  keepAwakeOnLidClose: false,
};

/** Invalid or missing device settings never enable power overrides. */
export function readPowerPreferences(file: string): PowerPreferences {
  try {
    return PowerPreferencesSchema.parse(JSON.parse(readFileSync(file, 'utf8')));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'ENOENT')
      console.warn('Could not read power preferences', error);
    return { ...DEFAULT_POWER_PREFERENCES };
  }
}

/** Rename commits both preferences together before the new policy is applied. */
export function writePowerPreferences(file: string, preferences: PowerPreferences): void {
  const value = PowerPreferencesSchema.parse(preferences);
  const temporary = `${file}.tmp`;
  mkdirSync(dirname(file), { recursive: true });
  try {
    writeFileSync(temporary, JSON.stringify(value), { mode: 0o600 });
    renameSync(temporary, file);
  } finally {
    rmSync(temporary, { force: true });
  }
}
