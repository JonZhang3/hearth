// Run one DOM fixture on demand; native focus and performance suites stay separate.
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');

const fixtures = {
  'windows-menu': { prefix: 'WINDOWS_MENU:', timeout: 60_000 },
  'source-control-notifications': { prefix: 'SC_NOTIFICATIONS:', timeout: 60_000 },
  'github-tasks': { prefix: 'GITHUB_TASKS:', timeout: 60_000 },
  'settings-loading': { prefix: 'SETTINGS_LOADING:', timeout: 60_000 },
  'scripts-control': { prefix: 'SCRIPTS_CONTROL_UI: ', timeout: 60_000 },
  'header-toolbar': { prefix: 'HEADER_TOOLBAR:', timeout: 30_000 },
  'sidebar-tools': { prefix: 'SIDEBAR_TOOLS:', timeout: 30_000 },
  'chat-details': { prefix: 'CHAT_DETAILS:', timeout: 60_000 },
  toast: { prefix: 'TOAST:', timeout: 30_000 },
  'provider-arguments': { prefix: 'PROVIDER_ARGUMENTS:', timeout: 30_000 },
  'sidebar-ordering': { prefix: 'SIDEBAR_ORDERING:', timeout: 60_000 },
  'chat-task-list': { prefix: 'CHAT_TASK_LIST:', timeout: 60_000 },
  'chat-title-settings': { prefix: 'CHAT_TITLE_SETTINGS:', timeout: 30_000 },
  'app-updates': { prefix: 'APP_UPDATES:', timeout: 30_000 },
  'tab-switcher': { prefix: 'TAB_SWITCHER:', timeout: 60_000 },
  'chat-composer-configuration': { prefix: 'CHAT_COMPOSER_CONFIGURATION:', timeout: 60_000 },
  'chat-scroll': { prefix: 'SCROLL_REGRESSION:', timeout: 60_000 },
  'chat-workspace-retention': { prefix: 'CHAT_WORKSPACE_RETENTION:', timeout: 60_000 },
  'chat-tool-layout': { prefix: 'TOOL_LAYOUT:', timeout: 60_000 },
  'website-favicon': { prefix: 'WEBSITE_FAVICON:', timeout: 30_000 },
};
const name = process.argv[2];
if (!Object.hasOwn(fixtures, name)) {
  console.error(`Select one fixture: ${Object.keys(fixtures).join(', ')}`);
  app.exit(1);
} else {
  const fixture = fixtures[name];
  const directory = mkdtempSync(join(tmpdir(), 'hearth-ui-fixture-'));
  app.setName('Hearth UI Fixture');
  app.setPath('userData', directory);
  let window;
  let finished = false;
  let handlingResult = false;
  const timer = setTimeout(() => finish(new Error(`${name} timed out`)), fixture.timeout);

  function finish(error) {
    if (finished) return;
    finished = true;
    clearTimeout(timer);
    if (error) console.error(error);
    if (window && !window.isDestroyed()) window.destroy();
    app.exit(error ? 1 : 0);
  }

  // Windows may still hold profile files during quit. Cleanup must not throw
  // into Electron's uncaught-exception dialog or replace the fixture result.
  app.on('quit', () => {
    try {
      rmSync(directory, { recursive: true, force: true, maxRetries: 3, retryDelay: 100 });
    } catch (error) {
      console.warn(`Could not remove temporary UI fixture profile: ${directory}`, error);
    }
  });
  app
    .whenReady()
    .then(async () => {
      const visible = process.env.HEARTH_RUN_WINDOW_TESTS === '1';
      if (!visible) app.dock?.hide();
      window = new BrowserWindow({
        width: name === 'website-favicon' ? 800 : name === 'chat-details' ? 1240 : 1100,
        height: name === 'website-favicon' ? 600 : 800,
        show: visible,
        webPreferences: {
          contextIsolation: true,
          nodeIntegration: false,
          backgroundThrottling: false,
          // Menu focus restoration and responsive geometry require frames in a hidden window.
          offscreen: name === 'windows-menu' && !visible,
        },
      });
      window.on('closed', () => {
        if (!finished) finish(new Error(`${name} closed before reporting a result`));
      });
      window.webContents.on('render-process-gone', (_event, details) => {
        finish(new Error(`${name} renderer exited: ${details.reason}`));
      });
      window.webContents.on('console-message', async (event) => {
        if (!event.message.startsWith(fixture.prefix) || handlingResult || finished) return;
        const result = event.message.slice(fixture.prefix.length);
        if (!/^(PASS|FAIL)(?:\s|$)/.test(result)) return;
        handlingResult = true;
        console.log(event.message);
        try {
          if (process.env.HEARTH_TEST_SCREENSHOT) {
            const screenshot = await window.webContents.capturePage();
            writeFileSync(process.env.HEARTH_TEST_SCREENSHOT, screenshot.toPNG());
          }
          finish(result.startsWith('PASS') ? undefined : new Error(event.message));
        } catch (error) {
          finish(error);
        }
      });
      const query =
        name === 'chat-task-list' ? '?autorun' : name === 'scripts-control' ? '?overflow' : '';
      await window.loadURL(`http://127.0.0.1:5174/test/${name}.html${query}`);
    })
    .catch(finish);
}
