import '../src/renderer/index.css';
import { useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { PlayIcon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { MorphingTabs } from '@hearth/ui/components/motion/morphing-tabs';
import {
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { HeaderToolbar, HeaderToolbarAction } from '../src/renderer/features/shell/header-toolbar';
import { initializeI18n } from '../src/renderer/i18n';

const ids = ['details', 'scripts', 'simulator', 'files', 'source', 'sidebar'];
let resize: (width: number) => void;
let setCount: (count: number) => void;
let invoked = '';
function PanelAction() {
  const [open, setOpen] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  return (
    <HeaderToolbarAction
      id="scripts"
      order={1}
      label="scripts"
      icon={PlayIcon}
      selected={open}
      onSelect={() => {
        invoked = 'scripts';
        setOpen(true);
      }}
    >
      {({ anchor }) => (
        <MorphPopover open={open} onOpenChange={setOpen} anchorElement={anchor}>
          <MorphPopoverTrigger>
            <Button size="icon-sm" aria-label="scripts">
              S
            </Button>
          </MorphPopoverTrigger>
          <MorphPopoverContent align="end" className="w-48">
            <input ref={input} defaultValue="retained" />
          </MorphPopoverContent>
        </MorphPopover>
      )}
    </HeaderToolbarAction>
  );
}
function Fixture() {
  const [width, setWidth] = useState(800);
  const [count, updateCount] = useState(2);
  resize = setWidth;
  setCount = updateCount;
  return (
    <TooltipProvider>
      <div data-fixture style={{ width, height: 500, display: 'flex' }}>
        <MorphingTabs
          items={Array.from({ length: count }, (_, i) => ({
            id: String(i),
            label: `Tab ${i}`,
            content: <textarea data-retained defaultValue="conversation" />,
          }))}
          tabEndContent={<button>+</button>}
          endContent={
            <HeaderToolbar>
              {ids.map((id, index) =>
                id === 'scripts' ? (
                  <PanelAction key={id} />
                ) : (
                  <HeaderToolbarAction
                    key={id}
                    id={id}
                    order={index}
                    label={id}
                    icon={PlayIcon}
                    selected={id === 'files'}
                    disabled={id === 'source'}
                    onSelect={() => {
                      invoked = id;
                    }}
                  >
                    <Button size="icon-sm" aria-label={id} disabled={id === 'source'}>
                      {index}
                    </Button>
                  </HeaderToolbarAction>
                ),
              )}
            </HeaderToolbar>
          }
        />
      </div>
    </TooltipProvider>
  );
}
const wait = () => new Promise((resolve) => setTimeout(resolve, 220));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
const hidden = () =>
  Array.from(
    document.querySelectorAll<HTMLElement>('[data-header-action][data-overflow="true"]'),
  ).map((el) => el.dataset.headerAction);
const more = () => document.querySelector<HTMLButtonElement>('[data-header-more]')!;
async function menu() {
  more().dispatchEvent(
    new PointerEvent('pointerdown', {
      bubbles: true,
      pointerType: 'mouse',
      button: 0,
      ctrlKey: false,
    }),
  );
  more().dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
  await wait();
}
async function run() {
  await initializeI18n(['en']);
  createRoot(document.getElementById('root')!).render(<Fixture />);
  await wait();
  await wait();
  const retained = document.querySelector('[data-retained]');
  assert(
    hidden().length === 0 && more().getAttribute('aria-hidden') === 'true',
    'Wide header overflowed',
  );
  resize(614);
  await wait();
  await wait();
  assert(hidden().join(',') === 'source,sidebar', `Wrong first overflow: ${hidden()}`);
  resize(574);
  await wait();
  assert(hidden().join(',') === 'files,source,sidebar', `Wrong incremental overflow: ${hidden()}`);
  for (let cycle = 0; cycle < 2; cycle++) {
    await menu();
    assert(
      document.querySelector('[data-slot="context-menu-content"][data-morph-ready="true"]') &&
        document.querySelector('[data-slot="context-menu-motion-surface"]'),
      'More did not use the animated menu surface',
    );
    await menu();
    assert(!document.querySelector('[role="menu"]'), 'Second trigger click reopened More');
  }
  await menu();
  const files = Array.from(
    document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]'),
  ).find((el) => el.textContent === 'files')!;
  assert(files?.getAttribute('aria-checked') === 'true', 'Opened action lost selected state');
  const source = Array.from(
    document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]'),
  ).find((el) => el.textContent === 'source')!;
  assert(source?.getAttribute('aria-disabled') === 'true', 'Disabled action became enabled');
  files.click();
  await wait();
  await wait();
  assert(invoked === 'files', 'Overflow action did not execute');
  more().focus();
  more().dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
  await wait();
  if (document.activeElement?.getAttribute('role') === 'menu') {
    document.activeElement.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }),
    );
    await wait();
  }
  assert(
    document.activeElement?.getAttribute('role') === 'menuitemcheckbox',
    'Keyboard could not navigate menu items',
  );
  document.activeElement.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
  );
  await wait();
  assert(document.activeElement === more(), 'Menu Escape did not restore focus to More');

  await menu();
  const outside = document.querySelector<HTMLTextAreaElement>('[data-retained]')!;
  outside.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse' }));
  outside.focus();
  outside.click();
  await wait();
  assert(!document.querySelector('[role="menu"]'), 'Outside click did not close More');
  assert(document.activeElement === outside, 'Closing More stole focus from the outside input');

  document.querySelector<HTMLButtonElement>('[aria-label="details"]')!.focus();
  resize(280);
  await wait();
  await wait();
  assert(hidden().length === 6, 'Small header did not collapse all actions');
  assert(document.activeElement === more(), 'Focus was left on a hidden launcher');
  await menu();
  Array.from(document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]'))
    .find((el) => el.textContent === 'scripts')!
    .click();
  await wait();
  await wait();
  const panel = document.querySelector<HTMLElement>('[data-morph-popover-portal] [role="dialog"]')!;
  assert(panel && panel.getBoundingClientRect().width > 0, 'Panel did not open from menu');
  const anchorRect = more().getBoundingClientRect();
  assert(
    Math.abs(panel.getBoundingClientRect().right - anchorRect.right) < 2,
    'Panel was not anchored to More',
  );
  const input = panel.querySelector('input')!;
  input.value = 'preserved';
  resize(800);
  await wait();
  await wait();
  assert(hidden().length === 0, 'Widening did not restore launchers');
  assert(
    document.querySelector('[data-morph-popover-portal] [role="dialog"] input') === input &&
      input.value === 'preserved',
    'Resize remounted the open panel',
  );
  input.focus();
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait();
  assert(
    document.activeElement?.getAttribute('aria-label') === 'scripts',
    'Panel did not return focus to restored launcher',
  );
  const tabWidth = () =>
    document.querySelector<HTMLElement>('[role="tab"]')!.getBoundingClientRect().width;
  const fullTabWidth = tabWidth();
  setCount(3);
  await wait();
  await wait();
  assert(hidden().length > 0, 'Adding a tab at fixed width did not overflow actions');
  assert(Math.abs(tabWidth() - fullTabWidth) < 1, 'Tabs shrank before actions overflowed');
  setCount(6);
  await wait();
  await wait();
  assert(hidden().length > 0, 'Extra tabs did not reclaim toolbar space');
  const stable = hidden().join(',');
  await wait();
  await wait();
  assert(hidden().join(',') === stable, 'Overflow oscillated without resize');
  assert(hidden().length === ids.length, 'Tabs shrank without collapsing all actions');
  assert(tabWidth() < fullTabWidth, 'Tabs did not shrink after all actions overflowed');
  setCount(2);
  await wait();
  await wait();
  assert(hidden().length === 0, 'Closing tabs at fixed width did not restore actions');
  assert(
    document.querySelector('[data-retained]') === retained,
    'Toolbar resize remounted tab content',
  );
  console.log(
    'HEADER_TOOLBAR:PASS responsive overflow, menu actions, anchors and retained content',
  );
}
void run().catch((error) => console.log(`HEADER_TOOLBAR:FAIL ${error.stack ?? error}`));
