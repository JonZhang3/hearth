import { describe, expect, test } from 'bun:test';
import { ProviderInstanceIdSchema, ProviderModelSchema } from '@hearth/contracts';
import { getReasoningEffort, normalizeModelSelection } from './model';

const instanceId = ProviderInstanceIdSchema.parse('codex');
const model = ProviderModelSchema.parse({
  id: 'model-a',
  name: 'Model A',
  reasoningEfforts: ['low', 'medium', 'high'],
  defaultReasoningEffort: 'medium',
  serviceTiers: [],
});

describe('model selection', () => {
  test('uses the model default when no effort was selected', () => {
    const selection = normalizeModelSelection({ instanceId, model: model.id }, model);
    expect(getReasoningEffort(selection)).toBe('medium');
  });

  test('keeps supported effort and replaces unsupported effort', () => {
    expect(
      getReasoningEffort(
        normalizeModelSelection(
          { instanceId, model: model.id, options: { reasoningEffort: 'high' } },
          model,
        ),
      ),
    ).toBe('high');
    expect(
      getReasoningEffort(
        normalizeModelSelection(
          { instanceId, model: model.id, options: { reasoningEffort: 'max' } },
          model,
        ),
      ),
    ).toBe('medium');
  });

  test('removes effort for models that do not support it', () => {
    const selection = normalizeModelSelection(
      { instanceId, model: 'model-b', options: { reasoningEffort: 'high' } },
      ProviderModelSchema.parse({
        id: 'model-b',
        name: 'Model B',
        reasoningEfforts: [],
        serviceTiers: [],
      }),
    );
    expect(selection.options).toBeUndefined();
  });
});
