import type { SyntaxLanguageId } from './language';
let dispose: ((prefix: string) => void) | undefined;

/** Opening a source file expresses intent; plain Chat startup does not initialize Monaco. */
export async function ensureMonacoLanguage(language: SyntaxLanguageId): Promise<void> {
  const setup = await import('./monaco-setup');
  await setup.ensureMonacoLanguage(language);
}

/** Disposal must never initialize an editor that has not been opened. */
export function disposeFileModels(prefix: string): void {
  dispose?.(prefix);
}

export function registerMonacoDisposer(callback: (prefix: string) => void): void {
  dispose = callback;
}
