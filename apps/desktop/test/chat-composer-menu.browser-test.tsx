import { useRef, useState } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { flushSync } from 'react-dom';
import {
  ComposerMenu,
  composerMenuItemId,
  type ComposerMenuItem,
} from '../src/renderer/features/chat/chat-composer-menu';

let root: Root | undefined;
let host: HTMLDivElement | undefined;
const items: ComposerMenuItem[] = Array.from({ length: 30 }, (_, index) => ({
  kind: 'file',
  label: `src/module-${String(index).padStart(2, '0')}.ts`,
  description: 'src',
  pathKind: 'file',
}));

/** Mounts an isolated command surface with no Chat store writes or Provider calls. */
export function mountComposerMenuFixture(): void {
  disposeComposerMenuFixture();
  host = document.createElement('div');
  host.dataset.composerMenuFixture = 'true';
  document.body.appendChild(host);
  root = createRoot(host);
  function Fixture() {
    const anchor = useRef<HTMLDivElement>(null);
    const menuRef = useRef<HTMLDivElement>(null);
    const [query, setQuery] = useState('');
    const [activeId, setActiveId] = useState(composerMenuItemId(items[0]!));
    const [open, setOpen] = useState(false);
    const [selected, setSelected] = useState('');
    const results = items.filter((item) => item.label.includes(query));
    const select = (item: ComposerMenuItem) => {
      setSelected(item.label);
      setOpen(false);
    };
    return (
      <div data-fixture-surface className="fixed inset-0 bg-background" style={{ padding: 40 }}>
        <output data-fixture-selection>{selected}</output>
        <div
          data-fixture-resize
          style={{
            position: 'absolute',
            top: 0,
            left: 0,
            height: 'calc(100vh - 120px)',
            transform: 'translate3d(80px, 80px, 0)',
            width: 'min(760px,calc(100vw - 160px))',
          }}
        >
          <div data-slot="chat-composer-shell" className="absolute bottom-0 w-full isolate">
            <div
              ref={anchor}
              data-fixture-composer
              className="relative z-10 rounded-2xl border bg-card p-4"
              style={{ height: 140 }}
            >
              <div
                contentEditable
                suppressContentEditableWarning
                role="combobox"
                aria-label="Completion validation"
                aria-expanded={open}
                onFocus={() => setOpen(true)}
                onInput={(event) => {
                  const value = event.currentTarget.textContent ?? '';
                  setQuery(value);
                  setOpen(true);
                  const first = items.find((item) => item.label.includes(value));
                  setActiveId(first ? composerMenuItemId(first) : '');
                }}
                onKeyDown={(event) => {
                  if (event.nativeEvent.isComposing || !open) return;
                  if (event.key === 'Escape') {
                    event.preventDefault();
                    setOpen(false);
                  } else if (['ArrowDown', 'ArrowUp'].includes(event.key)) {
                    event.preventDefault();
                    if (results.length)
                      setActiveId((id) =>
                        composerMenuItemId(
                          results[
                            (Math.max(
                              0,
                              results.findIndex((item) => composerMenuItemId(item) === id),
                            ) +
                              (event.key === 'ArrowDown' ? 1 : -1) +
                              results.length) %
                              results.length
                          ]!,
                        ),
                      );
                  } else if (['Enter', 'Tab'].includes(event.key)) {
                    event.preventDefault();
                    const item = results.find((item) => composerMenuItemId(item) === activeId);
                    if (item) select(item);
                  }
                }}
                className="min-h-10 outline-none"
              />
              {open ? (
                <ComposerMenu
                  anchor={anchor}
                  menuRef={menuRef}
                  items={results}
                  activeId={activeId}
                  status="ready"
                  onRetry={() => undefined}
                  onDismiss={() => setOpen(false)}
                  onActive={setActiveId}
                  onSelect={select}
                />
              ) : null}
            </div>
          </div>
        </div>
      </div>
    );
  }
  flushSync(() => root!.render(<Fixture />));
}

/** Checks the actual opaque viewport, Composer edge, and generated accessibility associations. */
export function assertComposerMenuSelectionVisible(): void {
  const menu = document.querySelector<HTMLElement>('[data-chat-composer-menu]')!;
  const list = menu.querySelector<HTMLElement>('[cmdk-list]')!;
  const selected = menu.querySelector<HTMLElement>('[cmdk-item][aria-selected="true"]')!;
  if (!selected) throw new Error('No active Command option.');
  const bounds = list.getBoundingClientRect();
  const row = selected.getBoundingClientRect();
  const style = getComputedStyle(list);
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
  const fadeTop = style.getPropertyValue('--composer-fade-top').includes('rem') ? 1.5 * rem : 0;
  const fadeBottom = style.getPropertyValue('--composer-fade-bottom').includes('rem')
    ? 1.5 * rem
    : 0;
  const composerTop = document
    .querySelector('[data-fixture-composer]')!
    .getBoundingClientRect().top;
  if (
    row.top < bounds.top + fadeTop - 1 ||
    row.bottom > Math.min(bounds.bottom - fadeBottom, composerTop) + 1
  )
    throw new Error(
      `Selected row is obscured: ${JSON.stringify({ row: { top: row.top, bottom: row.bottom }, top: bounds.top + fadeTop, bottom: bounds.bottom - fadeBottom, composerTop })}`,
    );
  if (menu.getBoundingClientRect().bottom <= composerTop)
    throw new Error('Command surface does not extend beneath the Composer.');
  const overlapTarget = document.elementFromPoint(
    menu.getBoundingClientRect().left + menu.clientWidth / 2,
    composerTop + 4,
  );
  if (overlapTarget && menu.contains(overlapTarget))
    throw new Error('Command surface paints above the Composer overlap.');
  const input = host!.querySelector('[contenteditable]')!;
  if (
    input.getAttribute('aria-controls') !== list.id ||
    input.getAttribute('aria-activedescendant') !== selected.id
  )
    throw new Error('Editor accessibility IDs do not match the Command elements.');
}

/** Ensures pointer highlighting near a faded edge does not pull the list beneath a stationary cursor. */
export async function assertComposerMenuPointerHoverStable(): Promise<void> {
  const menu = document.querySelector<HTMLElement>('[data-chat-composer-menu]')!;
  const list = menu.querySelector<HTMLElement>('[cmdk-list]')!;
  const composerTop = document
    .querySelector('[data-fixture-composer]')!
    .getBoundingClientRect().top;
  list.scrollTop = 100;
  await new Promise<void>((resolve) =>
    requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
  );
  const target = Array.from(menu.querySelectorAll<HTMLElement>('[cmdk-item]')).findLast((item) => {
    const rect = item.getBoundingClientRect();
    return rect.top >= list.getBoundingClientRect().top && rect.bottom <= composerTop;
  });
  if (!target) throw new Error('No visible edge option is available for pointer validation.');
  const before = list.scrollTop;
  target.dispatchEvent(new PointerEvent('pointermove', { bubbles: true }));
  await new Promise<void>((resolve) =>
    requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
  );
  if (list.scrollTop !== before)
    throw new Error(`Pointer hover moved the list from ${before} to ${list.scrollTop}.`);
}

/** Releases only the isolated fixture and its Portal. */
export function disposeComposerMenuFixture(): void {
  if (root) flushSync(() => root!.unmount());
  host?.remove();
  root = undefined;
  host = undefined;
}

/** Keeps the attached drawer aligned inside the translated retained workspace surface. */
export function assertComposerMenuGeometry(): void {
  const menu = document.querySelector<HTMLElement>('[data-chat-composer-menu]')!;
  const composer = document.querySelector<HTMLElement>('[data-fixture-composer]')!;
  const bounds = menu.getBoundingClientRect();
  const anchor = composer.getBoundingClientRect();
  const rem = parseFloat(getComputedStyle(document.documentElement).fontSize);
  const expected = {
    left: anchor.left + rem * 1.375,
    right: anchor.right - rem * 1.375,
    bottom: anchor.top + rem + 1,
  };
  for (const edge of ['left', 'right', 'bottom'] as const) {
    if (Math.abs(bounds[edge] - expected[edge]) > 1)
      throw new Error(`Menu ${edge}: expected ${expected[edge]}, received ${bounds[edge]}.`);
  }
}
