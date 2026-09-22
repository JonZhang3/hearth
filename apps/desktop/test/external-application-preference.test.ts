import { describe, expect, test } from 'bun:test';

import type { AvailableExternalApplication } from '@hearth/contracts';
import {
  DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY,
  readDefaultExternalApplication,
  resolveDefaultExternalApplication,
  writeDefaultExternalApplication,
} from '../src/renderer/features/external-applications/external-application-preference';

const applications: AvailableExternalApplication[] = [
  { id: 'vscode', label: 'VS Code', category: 'editor', iconDataUrl: null },
  { id: 'zed', label: 'Zed', category: 'editor', iconDataUrl: null },
];

describe('external application preference', () => {
  test('validates stored identifiers and writes explicit selections', () => {
    const values = new Map<string, string>([[DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY, 'zed']]);
    const storage = {
      getItem: (key: string) => values.get(key) ?? null,
      setItem: (key: string, value: string) => {
        values.set(key, value);
      },
    };
    expect(readDefaultExternalApplication(storage)).toBe('zed');
    writeDefaultExternalApplication('vscode', storage);
    expect(values.get(DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY)).toBe('vscode');
    values.set(DEFAULT_EXTERNAL_APPLICATION_STORAGE_KEY, 'arbitrary-command');
    expect(readDefaultExternalApplication(storage)).toBeNull();
  });

  test('falls back without replacing an unavailable explicit preference', () => {
    expect(resolveDefaultExternalApplication('zed', applications)).toBe('zed');
    expect(resolveDefaultExternalApplication('cursor', applications)).toBe('vscode');
    expect(resolveDefaultExternalApplication(null, applications)).toBe('vscode');
    expect(resolveDefaultExternalApplication('zed', [])).toBeNull();
  });
});
