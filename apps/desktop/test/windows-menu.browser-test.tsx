import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { WindowsHeader } from '../src/renderer/features/shell/windows-header';
import { WINDOWS_MENU_COMMANDS } from '../src/windows-menu';
import { initializeI18n, desktopI18n } from '../src/renderer/i18n';
import type { HearthDesktopApi } from '../src/preload';
const wait = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
let executed: { command: string; element: Element | null; selection: string } | undefined;
let revision = 0;
let clipboardText = '';
let captureCopyEvent = false;
window.hearth = {
  getPlatform: () => 'win32',
  system: {
    setWindowsHeaderAppearance: async () => null,
    getWindowsMenuState: async () => ({
      sessionId: String(++revision),
      commands: [...WINDOWS_MENU_COMMANDS],
    }),
    executeWindowsMenuCommand: async (_id: string, command: string) => {
      const input = document.activeElement as HTMLInputElement;
      executed = {
        command,
        element: input,
        selection: input.value?.slice(input.selectionStart ?? 0, input.selectionEnd ?? 0),
      };
      if ((command === 'copy' || command === 'paste') && input.closest('.monaco-editor')) {
        // Exercise Monaco's clipboard event handlers without reading or changing the OS clipboard.
        const data = new DataTransfer();
        if (command === 'paste') data.setData('text/plain', clipboardText);
        input.dispatchEvent(
          new ClipboardEvent(command, { bubbles: true, cancelable: true, clipboardData: data }),
        );
        if (command === 'copy') {
          clipboardText = data.getData('text/plain');
          captureCopyEvent = true;
        }
      }
      if (command === 'undo') document.execCommand('undo');
      return null;
    },
  },
} as unknown as HearthDesktopApi;
const trigger = (name: string) =>
  document.querySelector<HTMLButtonElement>(`[data-windows-menu-trigger="${name}"]`)!;
const shown = () =>
  document.querySelector<HTMLElement>('[data-windows-menu][data-state="open"]')?.dataset
    .windowsMenu;
function pointer(element: Element) {
  element.dispatchEvent(
    new PointerEvent('pointerdown', {
      bubbles: true,
      cancelable: true,
      pointerType: 'mouse',
      button: 0,
    }),
  );
  element.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1 }));
}
function key(element: Element | Window, value: string, extra = {}) {
  element.dispatchEvent(
    new KeyboardEvent('keydown', { key: value, bubbles: true, cancelable: true, ...extra }),
  );
}
async function run() {
  await initializeI18n(['en']);
  createRoot(document.getElementById('root')!).render(
    <>
      <WindowsHeader />
      <input data-editor defaultValue="hello world" />
      <button data-outside>Outside</button>
    </>,
  );
  await wait(300);
  const input = document.querySelector<HTMLInputElement>('[data-editor]')!;
  input.focus();
  input.setSelectionRange(0, 5);
  trigger('file').dispatchEvent(
    new PointerEvent('pointerover', { bubbles: true, pointerType: 'mouse' }),
  );
  await wait();
  assert(!shown(), 'Initial hover must not open');
  pointer(trigger('file'));
  await wait();
  assert(shown() === 'file', 'Click must open');
  pointer(trigger('file'));
  await wait();
  assert(!shown(), 'Second click must close');
  pointer(trigger('file'));
  await wait();
  trigger('edit').dispatchEvent(
    new PointerEvent('pointerover', { bubbles: true, pointerType: 'mouse' }),
  );
  await wait();
  assert(shown() === 'edit', 'Hover must switch an open menu');
  assert(
    document.querySelectorAll('[data-windows-menu][data-state="open"]').length === 1,
    'More than one menu opened',
  );
  pointer(document.querySelector('[data-windows-command="copy"]')!);
  await wait();
  assert(
    executed?.command === 'copy' && executed.element === input && executed.selection === 'hello',
    `Copy lost original editing focus/selection: ${JSON.stringify({ command: executed?.command, tag: executed?.element?.tagName, selection: executed?.selection, focus: document.activeElement?.tagName })}`,
  );
  assert(!shown(), 'Command must close menu');
  pointer(trigger('view'));
  await wait();
  key(document.activeElement!, 'Escape');
  await wait();
  assert(!shown() && document.activeElement === trigger('view'), 'Escape must restore title focus');
  key(trigger('view'), 'ArrowUp');
  await wait();
  assert(
    document.activeElement?.getAttribute('data-windows-command') === 'togglefullscreen',
    'ArrowUp did not enter the last command',
  );
  const outside = document.querySelector<HTMLButtonElement>('[data-outside]')!;
  pointer(outside);
  outside.focus();
  await wait();
  assert(
    !shown() && document.activeElement === outside,
    'Outside click stole focus or left menu open',
  );
  input.focus();
  key(window, 'F10');
  await wait();
  assert(document.activeElement?.closest('[role="menubar"]'), 'F10 did not focus menubar');
  key(document.activeElement!, 'ArrowDown');
  await wait();
  assert(
    document.activeElement?.hasAttribute('data-windows-command'),
    'Keyboard open did not focus command',
  );
  const previousMenu = shown();
  key(document.activeElement!, 'ArrowRight');
  await wait();
  assert(
    shown() === 'window',
    `Arrow navigation failed: ${previousMenu} -> ${shown()}, focus=${document.activeElement?.outerHTML}`,
  );
  window.dispatchEvent(new Event('blur'));
  await wait();
  assert(!shown(), 'Window blur must close');
  pointer(trigger('file'));
  await wait();
  const area = document.querySelector<HTMLElement>('.windows-header-safe-area')!;
  area.style.setProperty('--windows-header-safe-width', '90px');
  await wait(200);
  assert(trigger('application') && !shown(), 'Narrow layout must fold and close');
  assert(document.activeElement === trigger('application'), 'Folding lost focus');
  pointer(trigger('application'));
  await wait();
  assert(shown() === 'application', 'Compact click did not open');
  assert(
    document.querySelectorAll('[data-slot="dropdown-menu-sub-trigger"]').length === 4,
    'Compact menu lost groups',
  );
  key(document.activeElement!, 'Escape');
  await wait();
  key(window, 'e', { altKey: true });
  await wait(200);
  assert(
    document.querySelector('[data-windows-submenu="edit"][data-state="open"]'),
    'Compact Alt+E did not open editing submenu',
  );
  window.dispatchEvent(new Event('blur'));
  await wait();
  area.style.removeProperty('--windows-header-safe-width');
  await wait(200);
  assert(!trigger('application'), 'Wide layout did not restore titles');
  const { monaco } = await import('../src/renderer/features/files/monaco-setup');
  const container = document.createElement('div');
  container.style.cssText = 'width:700px;height:200px';
  document.body.append(container);
  const editor = monaco.editor.create(container, { value: 'alpha beta', language: 'plaintext' });
  editor.focus();
  editor.executeEdits('fixture', [{ range: new monaco.Range(1, 1, 1, 6), text: 'gamma' }]);
  editor.pushUndoStop();
  await wait();
  const { captureEditorMenuTarget } = await import('../src/renderer/menu-edit-target');
  assert(
    captureEditorMenuTarget(document.activeElement as HTMLElement),
    `Monaco menu target absent: ${editor.hasTextFocus()} ${document.activeElement?.tagName}`,
  );
  pointer(trigger('edit'));
  await wait();
  pointer(document.querySelector('[data-windows-command="undo"]')!);
  await wait(200);
  assert(editor.getValue() === 'alpha beta', 'Monaco undo did not reach its model');
  async function editCommand(command: string) {
    pointer(trigger('edit'));
    await wait();
    pointer(document.querySelector(`[data-windows-command="${command}"]`)!);
    await wait(200);
  }
  await editCommand('redo');
  assert(editor.getValue() === 'gamma beta', 'Monaco redo lost undo stack');
  editor.focus();
  editor.setSelection(new monaco.Selection(1, 1, 1, 6));
  await wait();
  await editCommand('copy');
  assert(
    captureCopyEvent && clipboardText === 'gamma',
    'Monaco copy did not preserve model selection',
  );
  clipboardText = 'delta';
  editor.focus();
  editor.setSelection(new monaco.Selection(1, 1, 1, 6));
  await wait();
  await editCommand('paste');
  assert(editor.getValue() === 'delta beta', 'Monaco paste did not replace original selection');
  editor.updateOptions({ readOnly: true });
  await editCommand('delete');
  assert(editor.getValue() === 'delta beta', 'Read-only Monaco was edited');
  editor.updateOptions({ readOnly: false });
  editor.focus();
  await wait();
  pointer(trigger('edit'));
  await wait();
  const replacement = monaco.editor.createModel('replacement');
  editor.setModel(replacement);
  pointer(document.querySelector('[data-windows-command="delete"]')!);
  await wait(200);
  assert(replacement.getValue() === 'replacement', 'Menu command edited a replacement model');
  editor.dispose();
  replacement.dispose();
  container.remove();
  document.documentElement.classList.add('dark');
  pointer(trigger('view'));
  await wait();
  await desktopI18n.changeLanguage('zh-CN');
  document.documentElement.classList.remove('dark');
  await wait();
  console.log(
    'WINDOWS_MENU:PASS clicks, hover switching, keyboard, focus, compact layout, Monaco clipboard/undo/read-only/model replacement and dismissal',
  );
}
void run().catch((error) => console.log(`WINDOWS_MENU:FAIL ${error.stack ?? error}`));
