require('../../../scripts/require-window-tests.cjs')();
// Start Renderer Vite on port 5187, then run from the repo root:
// apps/desktop/node_modules/.bin/electron apps/desktop/test/scripts-control.electron.cjs
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, mkdirSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');

const directory = mkdtempSync(path.join(tmpdir(), 'hearth-scripts-control-'));
const screenshotDirectory = process.env.HEARTH_SCRIPTS_SCREENSHOTS;
app.setPath('userData', directory);
let window;
let finished = false;
const timeout = setTimeout(
  () => finish(1, new Error('Command popover regression timed out')),
  60000,
);
function finish(code, error) {
  if (finished) return;
  finished = true;
  clearTimeout(timeout);
  if (error) console.error(error);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}

app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      width: 900,
      height: 650,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        backgroundThrottling: false,
      },
    });
    app.focus({ steal: true });
    window.focus();
    window.webContents.focus();
    await window.loadURL('about:blank');
    window.webContents.debugger.attach('1.3');
    await window.webContents.debugger.sendCommand('Emulation.setFocusEmulationEnabled', {
      enabled: true,
    });
    window.webContents.on('console-message', async (event) => {
      if (event.message.startsWith('SCRIPTS_CONTROL_UI: FAIL'))
        return finish(1, new Error(event.message));
      if (event.message !== 'SCRIPTS_CONTROL_UI: READY') return;
      try {
        const evaluate = (source) => window.webContents.executeJavaScript(source);
        const paint = () =>
          evaluate('new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 200)))');
        const press = async (keyCode) => {
          window.webContents.sendInputEvent({ type: 'keyDown', keyCode });
          if (keyCode === 'Return' || keyCode === 'Space')
            window.webContents.sendInputEvent({
              type: 'char',
              keyCode: keyCode === 'Return' ? '\r' : ' ',
            });
          window.webContents.sendInputEvent({ type: 'keyUp', keyCode });
          await paint();
        };
        const click = async (selector) => {
          const point = await evaluate(`(() => {
            const rect = document.querySelector(${JSON.stringify(selector)}).getBoundingClientRect();
            return { x: Math.round(rect.left + rect.width / 2), y: Math.round(rect.top + rect.height / 2) };
          })()`);
          window.webContents.sendInputEvent({ type: 'mouseMove', ...point });
          window.webContents.sendInputEvent({
            type: 'mouseDown',
            button: 'left',
            clickCount: 1,
            ...point,
          });
          window.webContents.sendInputEvent({
            type: 'mouseUp',
            button: 'left',
            clickCount: 1,
            ...point,
          });
          await paint();
        };
        const expanded = () =>
          evaluate(
            'document.querySelector("button[aria-label=Commands]").getAttribute("aria-expanded") === "true"',
          );
        const panelHasFocus = () =>
          evaluate(
            'document.querySelector("[data-scripts-popover]")?.closest("[role=dialog]").contains(document.activeElement)',
          );
        const focusTrigger = () =>
          evaluate('document.querySelector("button[aria-label=Commands]").focus()');
        const addHasFocus = () =>
          evaluate('document.activeElement?.textContent.includes("Add Command")');
        const firstHasFocus = () =>
          evaluate(
            'document.activeElement?.closest("[data-script-row]") === document.querySelector("[data-script-row]")',
          );
        const panelItselfHasFocus = () =>
          evaluate('document.activeElement === document.querySelector("[data-scripts-popover]")');
        const rowsAreClear = () =>
          evaluate(`(() => {
            const transparent = element => /^(?:rgba\\(0, 0, 0, 0\\)|transparent)$/.test(getComputedStyle(element).backgroundColor);
            return [...document.querySelectorAll('[data-script-row]')].every(transparent);
          })()`);
        await click('button[aria-label="Commands"]');
        if (await expanded())
          throw new Error('Native trigger click must close an expanded popover');
        await click('button[aria-label="Commands"]');
        if (!(await expanded()) || !(await panelItselfHasFocus()))
          throw new Error('Second native trigger click must reopen and focus the panel');
        if (!(await rowsAreClear()))
          throw new Error('Native pointer opening must leave all command rows unhighlighted');
        await press('Down');
        if (!(await firstHasFocus()))
          throw new Error('ArrowDown from the panel must focus the first command');
        await press('Down');
        if (
          !(await evaluate(
            'document.activeElement?.closest("[data-script-row]")?.textContent.includes("Typecheck")',
          ))
        )
          throw new Error('Second ArrowDown from the panel must advance to the next command');
        const firstRowPoint = await evaluate(`(() => {
          const rect = document.querySelector('[data-script-row]').getBoundingClientRect();
          return { x: Math.round(rect.left + rect.width / 2), y: Math.round(rect.top + rect.height / 2) };
        })()`);
        window.webContents.sendInputEvent({ type: 'mouseMove', ...firstRowPoint });
        await paint();
        if (
          !(await evaluate(
            'document.activeElement?.closest("[data-script-row]")?.textContent.includes("Typecheck")',
          )) ||
          !(await evaluate(`(() => {
            const rows = [...document.querySelectorAll('[data-script-row]')];
            const transparent = element => /^(?:rgba\\(0, 0, 0, 0\\)|transparent)$/.test(getComputedStyle(element).backgroundColor);
            return rows[0].matches(':hover') && !transparent(rows[0]) && transparent(rows[1]);
          })()`))
        )
          throw new Error(
            'Pointer hover must clear the previous keyboard row highlight while preserving keyboard focus',
          );
        for (const key of ['Return', 'Space']) {
          await press('Escape');
          await focusTrigger();
          await evaluate(`(() => {
            window.scriptsControlNativeKey = null;
            document.addEventListener('keydown', event => {
              window.scriptsControlNativeKey = { key: event.key, code: event.code };
            }, { once: true, capture: true });
          })()`);
          await press(key);
          if (!(await expanded()) || !(await firstHasFocus()))
            throw new Error(
              `Native ${key} must open the popover at its first command: ${await evaluate(`JSON.stringify({
                activeElement: document.activeElement?.outerHTML,
                expanded: document.querySelector('button[aria-label="Commands"]').getAttribute('aria-expanded'),
                panelPresent: Boolean(document.querySelector('[data-scripts-popover]')),
                documentHasFocus: document.hasFocus(),
                nativeKey: window.scriptsControlNativeKey,
              })`)}`,
            );
        }
        await focusTrigger();
        await press('Down');
        if (!(await firstHasFocus()))
          throw new Error('ArrowDown from the focused trigger must reenter the first command');
        await focusTrigger();
        await press('Up');
        if (!(await addHasFocus()))
          throw new Error('ArrowUp from the focused trigger must reenter Add Command');
        await press('Home');
        await press('Down');
        if (
          !(await evaluate(
            'document.activeElement?.closest("[data-script-row]")?.textContent.includes("Typecheck")',
          ))
        ) {
          throw new Error('Native ArrowDown did not advance to the second command');
        }
        await press('Tab');
        if (
          !(await evaluate('document.activeElement?.getAttribute("aria-label") === "Edit Command"'))
        ) {
          throw new Error('Native Tab did not expose the command edit action');
        }
        await press('Tab');
        if (
          !(await evaluate(
            'document.activeElement?.getAttribute("aria-label") === "Delete Command"',
          ))
        ) {
          throw new Error('Native Tab did not expose the command delete action');
        }
        await click('[aria-label="Stop Desktop Dev"]');
        if (
          !(await evaluate(
            `document.querySelector('button[aria-label="Commands"]').getAttribute('aria-expanded') === 'true' && document.querySelector('[aria-label="Stop Desktop Dev"]').disabled`,
          ))
        ) {
          throw new Error('Native stop click must keep the pending popover open');
        }
        if (!(await panelHasFocus()))
          throw new Error('Pending stop must retain keyboard focus within the popover');
        await evaluate('window.scriptsControlFixture.completeStop()');
        await paint();
        if (!(await panelHasFocus()))
          throw new Error(
            'Completing stop and removing its action must retain focus within the popover',
          );
        await press('End');
        if (!(await addHasFocus()))
          throw new Error('Arrow navigation must remain usable after stop completion');
        await evaluate('window.scriptsControlFixture.restoreRunning()');
        for (const dark of [true, false]) {
          await evaluate(
            `document.documentElement.classList.toggle('dark', ${dark}); document.activeElement?.blur()`,
          );
          const triggerPoint = await evaluate(`(() => {
            const rect = document.querySelector('button[aria-label="Commands"]').getBoundingClientRect();
            return { x: Math.round(rect.left + rect.width / 2), y: Math.round(rect.top + rect.height / 2) };
          })()`);
          window.webContents.sendInputEvent({ type: 'mouseMove', ...triggerPoint });
          await paint();
          if (!(await rowsAreClear()))
            throw new Error(`${dark ? 'Dark' : 'Light'} idle command rows must not be highlighted`);
          const point = await evaluate(`(() => {
          const row = document.querySelector('[data-script-row]');
          const rect = row.getBoundingClientRect();
          return { x: Math.round(rect.left + rect.width / 2), y: Math.round(rect.top + rect.height / 2) };
        })()`);
          window.webContents.sendInputEvent({ type: 'mouseMove', ...point });
          await paint();
          const result = await evaluate(`(() => {
          const row = document.querySelector('[data-script-row]');
          const transparent = (element) => {
            const value = getComputedStyle(element).backgroundColor;
            return value === 'rgba(0, 0, 0, 0)' || value === 'transparent' || /\\/\\s*0(?:\\.0+)?\\)$/.test(value);
          };
          return {
            hovered: row.matches(':hover'),
            rowPainted: !transparent(row),
            buttonsTransparent: [...row.querySelectorAll('button')].every(transparent),
            nextRowClear: transparent(document.querySelectorAll('[data-script-row]')[1]),
          };
        })()`);
          if (!Object.values(result).every(Boolean))
            throw new Error(
              `${dark ? 'Dark' : 'Light'} single-row hover failed: ${JSON.stringify(result)}`,
            );
          if (screenshotDirectory) {
            mkdirSync(screenshotDirectory, { recursive: true });
            writeFileSync(
              path.join(screenshotDirectory, `${dark ? 'dark' : 'light'}-hover.png`),
              (await window.capturePage()).toPNG(),
            );
          }
          for (const label of ['Edit Command', 'Delete Command']) {
            const actionPoint = await evaluate(`(() => {
              const button = document.querySelectorAll('[data-script-row]')[1].querySelector('[aria-label="${label}"]');
              if (button.disabled) throw new Error('Hover fixture action must be enabled');
              const rect = button.getBoundingClientRect();
              return { x: Math.round(rect.left + rect.width / 2), y: Math.round(rect.top + rect.height / 2) };
            })()`);
            window.webContents.sendInputEvent({ type: 'mouseMove', ...actionPoint });
            await paint();
            if (
              !(await evaluate(`(() => {
              const rows = [...document.querySelectorAll('[data-script-row]')];
              const transparent = element => /^(?:rgba\\(0, 0, 0, 0\\)|transparent)$/.test(getComputedStyle(element).backgroundColor);
              return rows[1].matches(':hover') && !transparent(rows[1]) && transparent(rows[0]) && [...rows[1].querySelectorAll('button')].every(transparent);
            })()`))
            )
              throw new Error(
                `${dark ? 'Dark' : 'Light'} ${label} hover introduced a nested background`,
              );
          }
          window.webContents.sendInputEvent({ type: 'mouseMove', x: 100, y: 400 });
          await paint();
        }
        await press('Escape');
        if (
          !(await evaluate(
            'document.querySelector("button[aria-label=Commands]").getAttribute("aria-expanded") === "false"',
          ))
        ) {
          throw new Error('Native Escape failed to close command popover');
        }
        console.log(
          'SCRIPTS_CONTROL_UI: PASS browser interactions, native pointer opening, native keyboard, single-row hover in both themes',
        );
        finish(0);
      } catch (error) {
        finish(1, error);
      }
    });
    await window.loadURL(
      process.env.HEARTH_SCRIPTS_TEST_URL ?? 'http://127.0.0.1:5187/test/scripts-control.html',
    );
  })
  .catch((error) => finish(1, error));
