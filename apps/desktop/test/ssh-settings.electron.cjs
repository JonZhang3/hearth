const { app, BrowserWindow } = require('electron');
const { mkdtempSync, rmSync, mkdirSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-ssh-ui-'));
app.setPath('userData', directory);
let window;
const timer = setTimeout(() => finish(new Error('SSH Settings UI timeout.')), 30000);
function finish(error) {
  clearTimeout(timer);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  if (error) console.error(error);
  app.exit(error ? 1 : 0);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      width: 1000,
      height: 800,
      show: false,
      webPreferences: { contextIsolation: true, nodeIntegration: false },
    });
    window.webContents.on('console-message', async (event) => {
      if (event.level === 'error') console.error(event.message);
      if (event.message.startsWith('SSH_SETTINGS_UI: FAIL')) finish(new Error(event.message));
      if (event.message !== 'SSH_SETTINGS_UI: READY') return;
      try {
        const output = path.resolve('output/playwright/ssh-settings');
        mkdirSync(output, { recursive: true });
        writeFileSync(path.join(output, 'host-trust.png'), (await window.capturePage()).toPNG());
        console.log(
          'SSH_SETTINGS_UI:',
          await window.webContents.executeJavaScript('window.verifySshSettings()'),
        );
        for (const width of [1000, 520]) {
          window.setSize(width, 800);
          await new Promise((resolve) => setTimeout(resolve, 100));
          const point = await window.webContents.executeJavaScript(`(() => {
            const row = document.getElementById('ssh-host');
            if (row.getBoundingClientRect().right > innerWidth || document.documentElement.scrollWidth > innerWidth) throw new Error('Host row overflowed.');
            const rect = document.querySelector('button[aria-label="主机智能体与账号"]').getBoundingClientRect();
            return { x: Math.round(rect.x + rect.width / 2), y: Math.round(rect.y + rect.height / 2) };
          })()`);
          window.webContents.sendInputEvent({ type: 'mouseMove', x: 0, y: 0 });
          window.webContents.sendInputEvent({ type: 'mouseMove', ...point });
          await new Promise((resolve) => setTimeout(resolve, 300));
          await window.webContents.executeJavaScript(
            `if (!document.querySelector('[role="tooltip"]')?.textContent.includes('主机智能体与账号')) throw new Error('Host action tooltip is missing.');`,
          );
          writeFileSync(
            path.join(output, `host-actions-${width}.png`),
            (await window.capturePage()).toPNG(),
          );
        }
        await window.webContents.executeJavaScript('window.setSshHostConnected(true)');
        window.webContents.sendInputEvent({ type: 'mouseMove', x: 0, y: 0 });
        await new Promise((resolve) => setTimeout(resolve, 500));
        await window.webContents.executeJavaScript(`
          for (const label of ['断开连接', '端口转发']) {
            if (!document.querySelector('button[aria-label="' + label + '"] svg')) throw new Error('Connected host action icon is missing: ' + label);
          }
        `);
        writeFileSync(
          path.join(output, 'host-actions-connected.png'),
          (await window.capturePage()).toPNG(),
        );
        await window.webContents.executeJavaScript(
          `document.querySelector('button[aria-label="SSH 免密登录"]').click()`,
        );
        await new Promise((resolve) => setTimeout(resolve, 150));
        await window.webContents.executeJavaScript(`
          const dialog = document.querySelector('[role="dialog"]');
          const checkbox = document.getElementById('ssh-passwordless');
          if (!dialog || checkbox?.getAttribute('aria-checked') !== 'false') throw new Error('Key setup should be opt-in.');
          const bounds = dialog.getBoundingClientRect();
          if (bounds.left < 0 || bounds.right > innerWidth || bounds.top < 0 || bounds.bottom > innerHeight) throw new Error('Key setup dialog overflowed.');
        `);
        writeFileSync(
          path.join(output, 'passwordless-setup.png'),
          (await window.capturePage()).toPNG(),
        );
        console.log('SSH_HOST_ACTIONS_UI: PASS');
        finish();
      } catch (error) {
        finish(error);
      }
    });
    await window.loadURL('http://127.0.0.1:5187/test/ssh-settings.html');
  })
  .catch(finish);
