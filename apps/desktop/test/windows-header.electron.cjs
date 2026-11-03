require('../../../scripts/require-window-tests.cjs')();
// Start Vite on 5197 with vite.renderer.config.mts. Bundle src/main/windows-chrome.ts
// as CJS to HEARTH_WINDOWS_CHROME, src/main/application-menu.ts to HEARTH_WINDOWS_MENU,
// and src/main/windows-menu.ts to HEARTH_WINDOWS_COMMANDS.
const { app, BrowserWindow, Menu, ipcMain, desktopCapturer } = require('electron');
const { mkdtempSync, readFileSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const assert = require('node:assert/strict');
const profile = mkdtempSync(path.join(tmpdir(), 'hearth-windows-header-'));
app.setPath('userData', profile);
const { windowsChromeOptions, installWindowsChrome, rememberWindowsHeaderAppearance } = require(
  process.env.HEARTH_WINDOWS_CHROME,
);
const { createApplicationMenuTemplate } = require(process.env.HEARTH_WINDOWS_MENU);
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function captureWindow(window, name) {
  const sources = await desktopCapturer.getSources({
    types: ['window'],
    thumbnailSize: { width: 2200, height: 1600 },
  });
  const source = sources.find((source) => source.id === window.getMediaSourceId());
  if (source && !source.thumbnail.isEmpty())
    writeFileSync(path.join(profile, name + '-native.png'), source.thumbnail.toPNG());
}
const timeout = setTimeout(() => {
  console.error('Windows Header regression timed out');
  app.exit(1);
}, 60000);
app
  .whenReady()
  .then(async () => {
    if (process.platform !== 'win32') throw Error('This regression requires Windows.');
    Menu.setApplicationMenu(Menu.buildFromTemplate(createApplicationMenuTemplate(false, 'win32')));
    let child;
    let appearanceRequests = 0;
    let lastAppearance;
    const nativeUpdates = new Map();
    const observeOverlayUpdates = (window) => {
      nativeUpdates.set(window, 0);
      const update = window.setTitleBarOverlay.bind(window);
      window.setTitleBarOverlay = (options) => {
        nativeUpdates.set(window, nativeUpdates.get(window) + 1);
        return update(options);
      };
    };

    const controls = [];
    ipcMain.handle('fixture:appearance', (_event, value) => {
      appearanceRequests++;
      lastAppearance = { ...value };
      rememberWindowsHeaderAppearance(value);
      return null;
    });
    ipcMain.handle('fixture:maximized', () => child?.isMaximized() ?? false);
    ipcMain.handle('fixture:control', (_event, action) => {
      controls.push(action);
      return null;
    });
    ipcMain.handle('fixture:restore', () => {
      child.close();
      return null;
    });
    const win = new BrowserWindow({
      width: 1100,
      height: 760,
      show: false,
      ...windowsChromeOptions(process.platform, true),
      webPreferences: {
        preload: path.join(__dirname, 'windows-header.preload.cjs'),
        contextIsolation: true,
        sandbox: true,
        // Match the app: resize/zoom observers must run even if another window has focus.
        backgroundThrottling: false,
      },
    });
    observeOverlayUpdates(win);
    installWindowsChrome(win, true);
    const { WindowsMenuService } = require(process.env.HEARTH_WINDOWS_COMMANDS);
    const menus = new WindowsMenuService({
      packaged: false,
      platform: process.platform,
      window: () => win,
      target: () => {
        throw new Error('No registered guest');
      },
      quit: () => app.quit(),
    });
    ipcMain.handle('fixture:menu-state', (event, guestId) => menus.begin(event.sender, guestId));
    ipcMain.handle('fixture:menu-command', (event, id, command) =>
      menus.execute(event.sender, id, command),
    );
    win.webContents.setWindowOpenHandler(() => ({
      action: 'allow',
      overrideBrowserWindowOptions: {
        width: 700,
        height: 500,
        ...windowsChromeOptions(),
        maximizable: true,
        webPreferences: { sandbox: true, contextIsolation: true, backgroundThrottling: false },
      },
    }));
    win.webContents.on('did-create-window', (window) => {
      child = window;
      observeOverlayUpdates(child);
      installWindowsChrome(child);
    });
    const run = (code) => win.webContents.executeJavaScript(code);
    const input = async (keyCode, modifiers = []) => {
      win.webContents.sendInputEvent({ type: 'keyDown', keyCode, modifiers });
      win.webContents.sendInputEvent({ type: 'keyUp', keyCode, modifiers });
      await delay(200);
    };
    const checkResizeUpdates = async (window, label) => {
      await delay(300);
      const requestsBefore = appearanceRequests;
      const updatesBefore = [...nativeUpdates.values()].reduce((sum, count) => sum + count, 0);
      const [width, height] = window.getContentSize();
      for (let i = 1; i <= 10; i++) {
        window.setContentSize(width + i * 4, height + i * 2);
        await delay(40);
      }
      window.setContentSize(width, height);
      await delay(300);
      const requests = appearanceRequests - requestsBefore;
      const updates =
        [...nativeUpdates.values()].reduce((sum, count) => sum + count, 0) - updatesBefore;
      console.log(
        `WINDOWS_HEADER_RESIZE ${label}: appearance requests=${requests}, native overlay updates=${updates}`,
      );
      assert.equal(
        requests,
        0,
        'ordinary resize must only update geometry, without native appearance IPC',
      );
      assert.equal(
        updates,
        0,
        'ordinary resize must not invalidate native caption layers in any window',
      );
    };
    try {
      // Exercise the actual parser-rendered splash, without starting the app bundle.
      const startupMarkup = readFileSync(path.join(__dirname, '../index.html'), 'utf8')
        .replace(/<script type="module"[^>]*><\/script>/, '')
        .replace(/<img[^>]*>/, '');
      const startupCases = [
        { theme: 'dark', background: '#262624', foreground: '#faf9f5' },
        { theme: 'light', background: '#faf9f5', foreground: '#30302e' },
        { theme: 'dark', background: '#153047', foreground: '#f1e7d2', cached: true },
        { theme: 'light', background: '#f0e6d4', foreground: '#263746', cached: true },
      ];
      for (const [index, sample] of startupCases.entries()) {
        const file = path.join(profile, 'startup.html');
        const cached = sample.cached
          ? { [sample.theme]: { background: sample.background, foreground: sample.foreground } }
          : null;
        const seed = `<script>localStorage.setItem('hearth-theme', ${JSON.stringify(sample.theme)});localStorage.setItem('hearth-appearance-startup', ${JSON.stringify(JSON.stringify(cached))});</script>`;
        writeFileSync(file, startupMarkup.replace('<head>', '<head>' + seed));
        let firstPaintAppearance;
        if (index === 0)
          win.once('ready-to-show', () => {
            firstPaintAppearance = lastAppearance;
          });
        await win.loadFile(file);
        await delay(150);
        const expected = { color: sample.background, symbolColor: sample.foreground };
        assert.deepEqual(
          lastAppearance,
          expected,
          'startup native controls must use the same cached palette as the splash',
        );
        if (index === 0 && firstPaintAppearance)
          assert.deepEqual(
            firstPaintAppearance,
            expected,
            'first visible startup colors must match the splash',
          );
        if (index === 0 && !firstPaintAppearance)
          assert.equal(
            windowsChromeOptions(process.platform, true).titleBarOverlay.color,
            '#00000000',
            'before the parser reports its palette, caption controls must blend with the splash',
          );
        win.show();
        await captureWindow(win, `startup-${sample.theme}${sample.cached ? '-custom' : ''}`);
        win.hide();
      }
      await win.loadURL(
        process.env.HEARTH_WINDOWS_HEADER_URL ??
          'http://127.0.0.1:5197/test/fixtures/windows-header.html',
      );
      win.show();
      win.focus();
      for (
        let i = 0;
        i < 100 && !(await run('!!document.querySelector("[data-windows-header]")'));
        i++
      )
        await delay(100);
      const geometry = async () =>
        run(`(() => {
      const rect = (selector) => { const r = document.querySelector(selector).getBoundingClientRect(); return {x:r.x,y:r.y,width:r.width,height:r.height,bottom:r.bottom}; };
      return { header:rect('[data-windows-header]'), safe:rect('.windows-header-safe-area'), sidebar:rect('[data-slot="sidebar-container"]'), status:rect('[data-status-bar]'), viewport:innerHeight, overlay:navigator.windowControlsOverlay?.getTitlebarAreaRect().toJSON() };
    })()`);
      for (const zoom of [1, 1.25, 0.8]) {
        win.webContents.setZoomFactor(zoom);
        await delay(300);
        const g = await geometry();
        assert.equal(g.header.height, 40);
        assert.equal(g.sidebar.y, 40);
        assert.ok(g.status.bottom <= g.viewport + 1);
        assert.ok(g.safe.width < g.header.width);
        if (g.overlay?.width) {
          assert.ok(Math.abs(g.safe.width - g.overlay.width) <= 1);
          assert.ok(
            Math.abs(g.overlay.height - 40) <= 1,
            'native caption height must follow page zoom',
          );
        }
      }
      win.webContents.setZoomFactor(1);
      await delay(200);
      const headerAppearance = { ...lastAppearance };
      await run(`(() => {
        const splash = document.createElement('div');
        splash.id = 'startup-splash';
        splash.style.cssText = 'position:fixed;inset:0;background:#262624;color:#faf9f5';
        document.body.append(splash);
      })()`);
      await delay(150);
      assert.deepEqual(
        lastAppearance,
        { color: '#262624', symbolColor: '#faf9f5' },
        'mounted Header must retain the loading surface colors',
      );
      await run('document.getElementById("startup-splash").remove()');
      await delay(150);
      assert.deepEqual(
        lastAppearance,
        headerAppearance,
        'removing the splash must restore the Header colors',
      );
      await checkResizeUpdates(win, 'main');
      await run('document.querySelector("input").focus()');
      await input('Alt');
      assert.equal(await run('document.activeElement.getAttribute("role")'), 'menuitem');
      await input('Right');
      assert.equal(await run('document.activeElement.textContent'), 'Edit');
      await input('Escape');
      assert.equal(await run('document.activeElement.tagName'), 'INPUT');
      await input('F10');
      assert.equal(await run('document.activeElement.getAttribute("role")'), 'menuitem');
      await input('F10');
      assert.equal(await run('document.activeElement.tagName'), 'INPUT');
      await input('F10', ['shift']);
      assert.equal(
        await run('document.activeElement.tagName'),
        'INPUT',
        'Shift+F10 stays available for context menus',
      );
      await input('F10');
      await input('Down');
      assert.equal(
        await run(
          'document.querySelector("[data-windows-menu][data-state=open]")?.dataset.windowsMenu',
        ),
        'edit',
      );
      await input('Escape');
      assert.equal(await run('document.activeElement.textContent'), 'Edit');
      await input('f', ['alt']);
      assert.equal(
        await run(
          'document.querySelector("[data-windows-menu][data-state=open]")?.dataset.windowsMenu',
        ),
        'file',
      );
      await run('document.querySelectorAll("[role=menuitem]")[1].click()');
      await delay(200);
      assert.equal(
        await run(
          'document.querySelector("[data-windows-menu][data-state=open]")?.dataset.windowsMenu',
        ),
        'edit',
      );
      assert.equal(win.isMenuBarVisible(), false);
      const originalSize = win.getSize();
      win.setSize(840, 620);
      win.webContents.setZoomFactor(3);
      await delay(600);
      const overflow = await run(`(() => {
        const trigger = document.querySelector('[data-windows-menu-overflow]');
        const safe = document.querySelector('.windows-header-safe-area').getBoundingClientRect();
        return { visible: !!trigger, right: trigger?.getBoundingClientRect().right, safeRight: safe.right, hidden: document.querySelector('nav').inert };
      })()`);
      assert.ok(overflow.visible && overflow.hidden, 'narrow safe areas must fold the menubar');
      assert.ok(
        overflow.right <= overflow.safeRight,
        'folded menu must stay clear of native controls',
      );
      await run('document.querySelector("input").focus()');
      await input('F10');
      assert.equal(
        await run('document.activeElement.hasAttribute("data-windows-menu-overflow")'),
        true,
      );
      await input('Down');
      assert.equal(
        await run(
          'document.querySelector("[data-windows-menu][data-state=open]")?.dataset.windowsMenu',
        ),
        'application',
        'folded trigger must expose every application submenu',
      );
      await input('Escape');
      assert.equal(
        await run('document.activeElement.hasAttribute("data-windows-menu-overflow")'),
        true,
      );
      await input('e', ['alt']);
      assert.ok(
        await run('!!document.querySelector("[data-windows-submenu=edit][data-state=open]")'),
        'Alt shortcuts must still open individual folded menus',
      );
      await run('document.querySelector("[data-windows-menu-overflow]").click()');
      await delay(200);
      assert.equal(
        await run('!!document.querySelector("[data-windows-menu][data-state=open]")'),
        false,
        'Repeated click closes compact menu',
      );
      win.webContents.setZoomFactor(1);
      win.setSize(...originalSize);
      await delay(600);
      assert.equal(await run('!!document.querySelector("[data-windows-menu-overflow]")'), false);
      assert.equal(
        await run('document.activeElement.getAttribute("role")'),
        'menuitem',
        'focus survives unfolding',
      );
      await input('Escape');
      const updatesBeforeDark = nativeUpdates.get(win);
      await run('document.documentElement.classList.add("dark")');
      await delay(150);
      assert.equal(
        nativeUpdates.get(win),
        updatesBeforeDark + 1,
        'theme changes must still update native colors once',
      );
      writeFileSync(path.join(profile, 'dark.png'), (await win.webContents.capturePage()).toPNG());
      await captureWindow(win, 'dark');
      await run('document.documentElement.classList.remove("dark")');
      await delay(150);
      writeFileSync(path.join(profile, 'light.png'), (await win.webContents.capturePage()).toPNG());
      await captureWindow(win, 'light');
      win.maximize();
      await delay(250);
      assert.equal((await geometry()).header.height, 40);
      win.unmaximize();
      win.setFullScreen(true);
      await delay(300);
      assert.equal((await geometry()).header.height, 40);
      win.setFullScreen(false);
      await delay(300);
      await run('window.chromeFixture.detach()');
      for (
        let i = 0;
        i < 100 &&
        !(await run(
          '!!window.chromeFixture.child()?.document.querySelector("[data-detached-toggle-width]")',
        ));
        i++
      )
        await delay(50);
      child.maximize();
      await delay(300);
      assert.equal(
        await run(
          'window.chromeFixture.child().document.querySelector("[data-detached-toggle-width]").disabled',
        ),
        true,
      );
      child.unmaximize();
      await delay(300);
      assert.equal(
        await run(
          'window.chromeFixture.child().document.querySelector("[data-detached-toggle-width]").disabled',
        ),
        false,
      );
      await checkResizeUpdates(child, 'detached');
      await run(
        'window.chromeFixture.child().document.querySelector("[data-detached-toggle-width]").click()',
      );
      await delay(100);
      assert.equal(controls.at(-1), 'toggle-width');
      writeFileSync(
        path.join(profile, 'detached.png'),
        (await child.webContents.capturePage()).toPNG(),
      );
      await captureWindow(child, 'detached');
      console.log('WINDOWS_HEADER: passed; screenshots ' + profile);
      clearTimeout(timeout);
      app.exit(0);
    } catch (error) {
      console.error(error);
      clearTimeout(timeout);
      app.exit(1);
    }
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
