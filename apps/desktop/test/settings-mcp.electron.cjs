// Isolated Electron verification; does not start or restart the user's Hearth.
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, mkdirSync, writeFileSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join, resolve } = require('node:path');
const data = mkdtempSync(join(tmpdir(), 'hearth-mcp-ui-'));
app.setPath('userData', data);
let window;
const timer = setTimeout(() => finish(1), 45000);
function finish(code) {
  clearTimeout(timer);
  window?.destroy();
  rmSync(data, { recursive: true, force: true });
  app.exit(code);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      width: 1000,
      height: 850,
      show: false,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        backgroundThrottling: false,
      },
    });
    window.webContents.on('console-message', async (event) => {
      if (event.message.startsWith('MCP_SETTINGS_UI: FAIL')) {
        console.error(event.message);
        finish(1);
        return;
      }
      if (event.message !== 'MCP_SETTINGS_UI: READY') return;
      try {
        const execute = (code) => window.webContents.executeJavaScript(code);
        const key = async (keyCode) => {
          window.webContents.sendInputEvent({ type: 'keyDown', keyCode });
          if (keyCode === 'Return')
            window.webContents.sendInputEvent({ type: 'char', keyCode: '\r' });
          window.webContents.sendInputEvent({ type: 'keyUp', keyCode });
          await execute('new Promise(resolve=>setTimeout(resolve,60))');
        };
        await execute(
          `document.querySelector('[aria-label="Multiple fixture"]').click();new Promise(resolve=>setTimeout(resolve,100));`,
        );
        await key('Space');
        if ((await execute('JSON.stringify(window.selectFixtureValues())')) !== '[]')
          throw new Error('Space did not deselect default value');
        await key('Down');
        if ((await execute('document.activeElement.textContent.trim()')) !== 'Charlie')
          throw new Error('Arrow navigation did not skip disabled option');
        await key('Return');
        if ((await execute('JSON.stringify(window.selectFixtureValues())')) !== '["c"]')
          throw new Error(
            'Enter did not select value: ' +
              (await execute('JSON.stringify(window.selectFixtureValues())')),
          );
        if (
          !(await execute(
            `document.querySelector('#multiple-fixture [role="listbox"]').getAttribute('aria-hidden')==='false' && document.activeElement.getAttribute('role')==='option'`,
          ))
        )
          throw new Error('Multiple selection closed list or moved focus');
        await key('Home');
        await key('Space');
        if ((await execute('JSON.stringify(window.selectFixtureValues())')) !== '["c","a"]')
          throw new Error('Multiple values not retained');
        await key('Escape');
        if (
          !(await execute(
            `document.activeElement.getAttribute('aria-label')==='Multiple fixture' && document.querySelector('#multiple-fixture [role="listbox"]').getAttribute('aria-hidden')==='true'`,
          ))
        )
          throw new Error('Escape did not restore trigger focus');
        await key('Down');
        await key('Tab');
        if (
          !(await execute(
            `document.querySelector('#multiple-fixture [role="listbox"]').getAttribute('aria-hidden')==='true' && !document.querySelector('#multiple-fixture [role="listbox"]').contains(document.activeElement)`,
          ))
        )
          throw new Error('Tab trapped option focus');
        await execute(`document.getElementById('select-fixtures').hidden=true;`);
        const output = resolve('output/playwright/mcp-settings');
        mkdirSync(output, { recursive: true });
        for (const language of ['en', 'zh-CN'])
          for (const width of [600, 1000])
            for (const size of [11, 16])
              for (const theme of ['light', 'dark']) {
                window.setSize(width, 850);
                await window.webContents.executeJavaScript(
                  `window.mcpTestLanguage('${language}').then(()=>{ document.documentElement.classList.toggle('dark', ${theme === 'dark'}); document.documentElement.style.setProperty('--ui-font-size','${size}px'); return new Promise(resolve=>setTimeout(resolve,100)); });`,
                );
                const result = await window.webContents.executeJavaScript(
                  `({font:getComputedStyle(document.querySelector('[data-slot="mcp-name"]')).fontSize,heights:[...document.querySelectorAll('[data-slot="mcp-toolbar"] [data-slot="input-group"], [data-slot="mcp-toolbar"] button:not([role="option"])')].map(element=>element.getBoundingClientRect().height),overflow:document.documentElement.scrollWidth>innerWidth,label:document.querySelector('input').placeholder})`,
                );
                if (
                  result.font !== `${size}px` ||
                  result.overflow ||
                  result.heights.length !== 4 ||
                  result.heights.some((height) => height !== 32) ||
                  result.label !== (language === 'en' ? 'Filter' : '筛选')
                )
                  throw new Error(`MCP geometry ${JSON.stringify(result)}`);
                writeFileSync(
                  join(output, `${language}-${width}-${size}-${theme}.png`),
                  (await window.capturePage()).toPNG(),
                );
              }
        await window.webContents.executeJavaScript(
          `document.querySelector('[data-slot="mcp-toolbar"] button[data-variant="default"]').click(); new Promise(resolve=>setTimeout(resolve,150));`,
        );
        const footer = await execute(`(() => {
          const dialog = document.querySelector('[role="dialog"]');
          const body = dialog.querySelector('[data-slot="mcp-form-scroll"]');
          const footer = dialog.querySelector('[data-slot="dialog-footer"]');
          const before = footer.getBoundingClientRect();
          body.scrollTop = body.scrollHeight;
          const after = footer.getBoundingClientRect();
          const bounds = dialog.getBoundingClientRect();
          return {scrolled: body.scrollTop > 0, fixed: before.top === after.top && before.bottom === after.bottom, visible: after.bottom <= bounds.bottom && after.top >= bounds.top, overlap: body.getBoundingClientRect().bottom > after.top};
        })()`);
        if (!footer.scrolled || !footer.fixed || !footer.visible || footer.overlap)
          throw new Error(`MCP fixed footer ${JSON.stringify(footer)}`);
        await execute(`document.querySelector('[data-slot="mcp-form-scroll"]').scrollTop = 0`);
        writeFileSync(join(output, 'add-dialog.png'), (await window.capturePage()).toPNG());
        await execute(
          `document.querySelector('[data-slot="dialog-footer"] button').click(); new Promise(resolve=>setTimeout(resolve,150));`,
        );
        await execute(
          `document.querySelector('[aria-label="编辑 shared-docs"]').click(); new Promise(resolve=>setTimeout(resolve,250));`,
        );
        writeFileSync(join(output, 'edit-dialog.png'), (await window.capturePage()).toPNG());
        console.log('MCP_SETTINGS_UI: PASS');
        finish(0);
      } catch (error) {
        console.error(error);
        finish(1);
      }
    });
    await window.loadURL('http://127.0.0.1:5187/test/settings-mcp.html');
  })
  .catch((error) => {
    console.error(error);
    finish(1);
  });
