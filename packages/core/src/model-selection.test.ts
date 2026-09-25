import { describe, expect, test } from 'bun:test';
import { ProviderInstanceIdSchema, ProviderModelSchema } from '@hearth/contracts';
import { getFastMode, getModelVariant, getReasoningEffort, normalizeModelSelection } from './model';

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

  test('keeps only variants advertised by the selected model', () => {
    const variantModel = ProviderModelSchema.parse({
      id: 'openai/gpt',
      name: 'GPT',
      reasoningEfforts: [],
      serviceTiers: [],
      variantOptions: ['low', 'deep'],
    });
    const selected = normalizeModelSelection(
      { instanceId, model: variantModel.id, options: { variant: 'deep' } },
      variantModel,
    );
    expect(getModelVariant(selected)).toBe('deep');
    expect(normalizeModelSelection(selected, model).options).toEqual({ reasoningEffort: 'medium' });
  });

  test('migrates a saved Fast selection to the provider native priority tier', () => {
    const priorityModel = ProviderModelSchema.parse({
      id: 'gpt-6-luna',
      name: 'GPT-6 Luna',
      reasoningEfforts: ['low'],
      serviceTiers: ['priority'],
    });
    const selection = normalizeModelSelection(
      { instanceId, model: priorityModel.id, options: { fastMode: 'fast' } },
      priorityModel,
    );
    expect(getFastMode(selection)).toBe('priority');
  });
});
