import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { SegmentedSlider } from '@hearth/ui/components/segmented-slider';
import { ProviderModelSchema, type ProviderSettingsEntry } from '@hearth/contracts';
import { ProviderModelEffortPicker } from '../src/renderer/features/providers/provider-model-effort-picker';
import { initializeI18n } from '../src/renderer/i18n';

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}
async function until(predicate: () => boolean) {
  const deadline = Date.now() + 5000;
  while (!predicate()) {
    if (Date.now() > deadline)
      throw new Error(
        `Picker keyboard timeout: ${predicate}; focused: ${document.activeElement?.tagName}#${document.activeElement?.id}`,
      );
    await new Promise((resolve) => setTimeout(resolve, 30));
  }
}
function entry(instanceId: string, count: number): ProviderSettingsEntry {
  // Only the catalog fields are consumed by this isolated picker fixture.
  return {
    config: { instanceId, kind: 'codex', enabled: true, displayName: instanceId },
    snapshot: {
      models: Array.from({ length: count }, (_, index) =>
        ProviderModelSchema.parse({ id: `model-${index}`, name: `Model ${index}` }),
      ),
    },
  } as ProviderSettingsEntry;
}
function key(target: Element, name: string, init: KeyboardEventInit = {}) {
  const event = new KeyboardEvent('keydown', {
    key: name,
    bubbles: true,
    cancelable: true,
    ...init,
  });
  target.dispatchEvent(event);
  return event;
}

async function run() {
  await initializeI18n(['en']);
  const selected: string[] = [];
  const root = createRoot(document.getElementById('root')!);
  const noop = () => {};
  root.render(
    <ProviderModelEffortPicker
      entries={[entry('small', 3), entry('searchable', 12)]}
      value={{ instanceId: 'small', model: 'model-0' }}
      ariaLabel="Choose model"
      onSelectModel={(value) => selected.push(value.model)}
      onSelectEffort={noop}
      onSelectFastMode={noop}
      onSelectAuto={noop}
      onSelectVariant={noop}
    />,
  );
  await until(() => Boolean(document.querySelector('[aria-haspopup="dialog"]')));
  document.querySelector<HTMLButtonElement>('[aria-haspopup="dialog"]')!.click();
  await until(() =>
    Boolean(document.querySelector('[role="dialog"] button[aria-label="Choose model"]')),
  );
  const openModels = document.querySelector<HTMLButtonElement>(
    '[role="dialog"] button[aria-label="Choose model"]',
  )!;
  await until(() => getComputedStyle(openModels).visibility === 'visible');
  openModels.focus();
  openModels.click();
  await until(() => document.activeElement?.id === 'picker-provider-listbox');
  key(document.activeElement!, 'Enter');
  await until(() => document.activeElement?.id === 'picker-model-listbox');
  key(document.activeElement!, 'End');
  await until(
    () =>
      document.activeElement?.getAttribute('aria-activedescendant') === 'picker-model-listbox-2',
  );
  key(document.activeElement!, 'Home');
  await until(
    () =>
      document.activeElement?.getAttribute('aria-activedescendant') === 'picker-model-listbox-0',
  );
  key(document.activeElement!, 'ArrowDown');
  await until(
    () =>
      document.activeElement?.getAttribute('aria-activedescendant') === 'picker-model-listbox-1',
  );
  key(document.activeElement!, 'Enter');
  await until(() => selected.length === 1);
  assert(selected[0] === 'model-1', 'Keyboard must choose the active model');

  await until(() =>
    Boolean(document.querySelector('[role="dialog"] button[aria-label="Choose model"]')),
  );
  document
    .querySelector<HTMLButtonElement>('[role="dialog"] button[aria-label="Choose model"]')!
    .click();
  await until(() => document.activeElement?.id === 'picker-provider-listbox');
  key(document.activeElement!, 'ArrowDown');
  await until(
    () =>
      document.activeElement?.getAttribute('aria-activedescendant') === 'picker-provider-listbox-1',
  );
  key(document.activeElement!, 'Enter');
  await until(() => document.activeElement?.matches('input[type="search"]') === true);
  const search = document.activeElement!;
  const before = search.getAttribute('aria-activedescendant');
  const nextIndex = (Number(before?.split('-').at(-1)) + 1) % 12;
  for (const name of ['Home', 'End']) {
    for (const shiftKey of [false, true]) {
      assert(
        !key(search, name, { shiftKey }).defaultPrevented,
        `${name} must remain a text-editing key`,
      );
    }
  }
  for (const init of [{ isComposing: true }, { keyCode: 229 }]) {
    for (const name of ['ArrowDown', 'ArrowUp', 'Enter']) {
      assert(!key(search, name, init).defaultPrevented, `IME ${name} must remain unhandled`);
    }
  }
  await new Promise((resolve) => setTimeout(resolve, 100));
  assert(selected.length === 1, 'IME confirmation must not select a model');
  assert(
    search.getAttribute('aria-activedescendant') === before,
    'IME arrows must not move the cursor',
  );
  assert(document.activeElement === search, 'List effects must preserve search focus');
  key(search, 'ArrowDown');
  await until(
    () => search.getAttribute('aria-activedescendant') === `picker-model-listbox-${nextIndex}`,
  );
  key(search, 'Enter');
  await until(() => selected.length === 2);
  assert(selected[1] === `model-${nextIndex}`, 'Normal Enter must still select after composition');
  root.render(
    <div className="w-80 p-4">
      <button id="focus-origin">Focus origin</button>
      {[false, true].map((boost) => (
        <div key={String(boost)} className="py-4">
          <SegmentedSlider
            steps={['low', 'medium', 'high'].map((value) => ({ value, label: value }))}
            value="medium"
            onValueChange={noop}
            boost={boost}
            aria-label={boost ? 'Boost slider' : 'Plain slider'}
          />
        </div>
      ))}
    </div>,
  );
  await until(() => document.querySelectorAll('[role="slider"]').length === 2);
  // The Electron runner uses native pointer input to exercise hit testing and pointer capture.
  console.log('PICKER_KEYBOARD: POINTER_READY');
}
void run().catch((error) => console.error('PICKER_KEYBOARD: FAIL', error));
