import { expect, test } from 'bun:test';
import { ProviderModelSchema } from '@hearth/contracts';
import { visibleModelDescription } from '../src/renderer/features/providers/provider-model-description';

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
