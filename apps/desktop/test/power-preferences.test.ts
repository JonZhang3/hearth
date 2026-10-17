import { test, expect } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync, existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  readPowerPreferences,
  writePowerPreferences,
  DEFAULT_POWER_PREFERENCES,
} from '../src/main/power-preferences';

test('power preferences default off and persist both flags atomically', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-power-'));
  const file = join(directory, 'power.json');
  try {
    expect(readPowerPreferences(file)).toEqual(DEFAULT_POWER_PREFERENCES);
    const next = { preventSleep: true, keepAwakeOnLidClose: true };
    writePowerPreferences(file, next);
    expect(readPowerPreferences(file)).toEqual(next);
    expect(existsSync(`${file}.tmp`)).toBe(false);
    writeFileSync(file, '{"preventSleep":"yes"}');
    expect(readPowerPreferences(file)).toEqual(DEFAULT_POWER_PREFERENCES);
    writeFileSync(file, '{');
    expect(readPowerPreferences(file)).toEqual(DEFAULT_POWER_PREFERENCES);
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});
