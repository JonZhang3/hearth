import { ProviderModelSchema } from '@hearth/contracts';
import { visibleModelDescription } from '../src/renderer/features/providers/provider-model-description';
import { describe, expect, test } from 'bun:test';

import { terminalSessionDisplayTitle } from '../src/renderer/features/providers/provider-presentation';

describe('Provider presentation', () => {
  test('uses a chat title while retaining Provider identity as the fallback', () => {
    expect(
      terminalSessionDisplayTitle({ kind: 'pi', chatTitle: 'Build a release' }, 'π - hearth'),
    ).toBe('Build a release');
    expect(terminalSessionDisplayTitle({ kind: 'codex' }, 'codex - hearth')).toBe('Codex');
  });

  test('restores a terminal-owned title after the Agent exits', () => {
    expect(terminalSessionDisplayTitle(undefined, 'zsh in hearth')).toBe('zsh in hearth');
  });

  test('keeps a manual Terminal title above the Agent chat title', () => {
    expect(
      terminalSessionDisplayTitle(
        { kind: 'codex', chatTitle: 'Generated title' },
        'codex',
        'My task',
      ),
    ).toBe('My task');
  });
});

test('model descriptions omit missing copy and repeated model identity', () => {
  const model = ProviderModelSchema.parse({
    id: 'claude-fable-5-1',
    name: 'Fable 5.1',
    description: 'Fable 5.1 · Most powerful model',
  });
  expect(visibleModelDescription(model)).toBeUndefined();
  expect(visibleModelDescription({ ...model, description: model.id })).toBeUndefined();
  expect(visibleModelDescription({ ...model, description: undefined })).toBeUndefined();
  expect(
    visibleModelDescription({
      ...model,
      description: 'For demanding reasoning and long-horizon agentic work',
    }),
  ).toBe('For demanding reasoning and long-horizon agentic work');
});
