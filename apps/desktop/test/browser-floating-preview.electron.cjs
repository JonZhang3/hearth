require('../../../scripts/require-window-tests.cjs')();
// Start the desktop Vite server on port 5197 before running this fixture.
const { app, BrowserWindow, webContents, ipcMain } = require('electron');
const path = require('node:path');
const fs = require('node:fs');
const temp = fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'hearth-browser-frame-'));
const frameModule = path.join(temp, 'browser-frame-readiness.cjs');
require('node:child_process').execFileSync(
  'bun',
  [
    'build',
    path.join(__dirname, '../src/main/browser-frame-readiness.ts'),
    '--target=node',
    '--format=cjs',
    '--outfile',
    frameModule,
  ],
  { stdio: 'pipe' },
);
const { waitForBrowserFrame } = require(frameModule);
app.on('will-quit', () => fs.rmSync(temp, { recursive: true, force: true }));
app.setName('Hearth Floating Browser Regression');
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
app.whenReady().then(async () => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    show: true,
    webPreferences: {
      webviewTag: true,
      backgroundThrottling: false,
      preload: path.join(__dirname, 'browser-floating-preview.preload.cjs'),
    },
  });
  let releaseFrame;
  let frameRequestCount = 0;
  let frameGate = new Promise((resolve) => {
    releaseFrame = resolve;
  });
  ipcMain.handle('fixture:browser-frame', async (event, input) => {
    const guest = webContents.fromId(input.webContentsId);
    if (event.sender !== window.webContents || guest?.hostWebContents !== event.sender)
      throw new Error('Unexpected Browser fixture guest.');
    const requestId = ++frameRequestCount;
    const ready = await waitForBrowserFrame(
      guest,
      input,
      () => !guest.isDestroyed() && requestId === frameRequestCount,
    );
    if (!ready) return false;
    await frameGate;
    return requestId === frameRequestCount;
  });
  window.webContents.on('console-message', (event) => {
    if (event.level === 'error') console.error(event.message);
  });
  const checks = [];
  const timeout = setTimeout(() => {
    console.error('Floating Browser fixture timed out');
    app.exit(1);
  }, 60000);
  const run = (code) => window.webContents.executeJavaScript(code);
  const check = (name, value) => {
    if (!value) throw new Error(name);
    checks.push(name);
  };
  const rect = () =>
    run(
      `(()=>{const r=document.querySelector('[data-browser-floating-preview]').getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height}})()`,
    );
  const drag = async (from, to) => {
    window.webContents.sendInputEvent({
      type: 'mouseMove',
      x: Math.round(from.x),
      y: Math.round(from.y),
    });
    window.webContents.sendInputEvent({
      type: 'mouseDown',
      x: Math.round(from.x),
      y: Math.round(from.y),
      button: 'left',
      clickCount: 1,
    });
    window.webContents.sendInputEvent({
      type: 'mouseMove',
      x: Math.round(to.x),
      y: Math.round(to.y),
    });
    await wait(80);
    window.webContents.sendInputEvent({
      type: 'mouseUp',
      x: Math.round(to.x),
      y: Math.round(to.y),
      button: 'left',
      clickCount: 1,
    });
    await wait(120);
  };
  try {
    await window.loadURL('http://127.0.0.1:5197/test/browser-floating-preview.html');
    for (let i = 0; i < 100; i++) {
      if (
        await run(
          `Boolean(window.floatingBrowserFixture && document.querySelector('webview')?.getWebContentsId?.())`,
        ).catch(() => false)
      )
        break;
      await wait(50);
    }
    await wait(300);
    const guestId = await run(`document.querySelector('webview').getWebContentsId()`);
    const guest = webContents.fromId(guestId);
    await guest.executeJavaScript(
      'window.retainedMarker=42;document.querySelector("input").value="edited"',
    );
    const docked = await run(
      `(()=>{const r=document.querySelector('[data-workspace-retained-surface]').getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height}})()`,
    );
    check(
      'first mount uses the external layout anchor despite an internal Tab marker',
      docked.x === 248 && docked.y === 64 && docked.width === 520 && docked.height === 520,
    );
    check(
      'docked native content respects the main shell bottom-left corner',
      await run(
        `(()=>{const surface=document.querySelector('[data-workspace-retained-surface]');const r=surface.getBoundingClientRect();return getComputedStyle(surface).clipPath!=='none' && !document.elementsFromPoint(r.left+1,r.bottom-1).some(el=>el.tagName==='WEBVIEW') && document.elementsFromPoint(r.left+20,r.top+100).some(el=>el.tagName==='WEBVIEW')})()`,
      ),
    );
    await run('window.floatingBrowserFixture.open()');
    check(
      'floating chrome and retained webpage fade in together without replacing the guest',
      await run(
        `(async()=>{await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));const nodes=[document.querySelector('[data-browser-floating-preview]'),document.querySelector('[data-workspace-floating-surface]')];if(matchMedia('(prefers-reduced-motion: reduce)').matches)return nodes.every(el=>getComputedStyle(el).animationName==='none');const animations=nodes.map(el=>el.getAnimations().find(a=>a.animationName==='browser-floating-enter'));if(animations.some(a=>!a))return false;for(const a of animations){a.pause();a.currentTime=100}const opacity=nodes.map(el=>Number(getComputedStyle(el).opacity));const valid=opacity.every(value=>value>0 && value<1) && Math.abs(opacity[0]-opacity[1])<0.01;for(const a of animations)a.play();return valid && document.querySelector('webview').getWebContentsId()===${guestId}})()`,
      ),
    );
    await wait(250);
    check(
      'floating content is released from the main shell clip',
      await run(
        `getComputedStyle(document.querySelector('[data-workspace-retained-surface]')).clipPath==='none'`,
      ),
    );
    check(
      'the floating placeholder fills the real Tab panel and centers its content',
      await run(
        `(()=>{const el=document.querySelector('[data-browser-floating-tab-placeholder]');const panel=el.closest('[role=tabpanel]').getBoundingClientRect();const r=el.getBoundingClientRect();const first=el.firstElementChild.getBoundingClientRect();const last=el.lastElementChild.getBoundingClientRect();return Math.abs(r.width-panel.width)<1 && Math.abs(r.height-panel.height)<1 && Math.abs((last.left+last.right-panel.left-panel.right)/2)<1 && Math.abs((first.top+last.bottom-panel.top-panel.bottom)/2)<1})()`,
      ),
    );
    check(
      'floating keeps a marked original Tab and a return action in its pane',
      await run(
        `Boolean(document.querySelector('[data-browser-floating-tab-indicator]') && document.querySelector('[data-workspace-tab-layout-root] [data-browser-floating-tab-placeholder] button')?.textContent==='Return here')`,
      ),
    );
    await run(`document.querySelector('[data-browser-floating-tab-placeholder] button').click()`);
    check(
      'closing retains both layers until their fade-out completes',
      await run(
        `(()=>{const chrome=document.querySelector('[data-browser-floating-preview][data-floating-closing]');const guest=document.querySelector('[data-workspace-floating-surface][data-floating-closing]');return matchMedia('(prefers-reduced-motion: reduce)').matches || (chrome && guest && [chrome,guest].every(el=>getComputedStyle(el).animationName==='browser-floating-exit'))})()`,
      ),
    );
    await wait(350);
    check(
      'the restored guest stays transparent until its new-size frame is confirmed',
      await run(
        `(()=>{const view=document.querySelector('webview');return view.hasAttribute('data-browser-restoring-frame') && getComputedStyle(view).opacity==='0' && view.getBoundingClientRect().width===520})()`,
      ),
    );
    check('same-size restore notifications issue only one frame request', frameRequestCount === 1);
    await run(
      `document.querySelector('[data-workspace-tab-layout-root] [data-workspace-tab-anchor]').style.width='480px'`,
    );
    await wait(150);
    check(
      'a resized restore supersedes the earlier request without revealing stale pixels',
      frameRequestCount === 2 &&
        (await run(
          `getComputedStyle(document.querySelector('webview')).opacity==='0' && document.querySelector('webview').getBoundingClientRect().width===480`,
        )),
    );
    // Force a transient post-response size, then restore the actual size before the next
    // animation frame. This reproduces A -> B -> A without native paint timing assumptions.
    await run(`(()=>{
      const view=document.querySelector('webview');
      const measure=view.getBoundingClientRect.bind(view);
      view.getBoundingClientRect=()=>{
        view.getBoundingClientRect=measure;
        const rect=measure();
        return new DOMRect(rect.x,rect.y,rect.width+10,rect.height);
      };
    })()`);
    releaseFrame();
    frameGate = Promise.resolve();
    await wait(250);
    check(
      'a completed frame request is retried when the viewport returns to its previous size',
      frameRequestCount === 3,
    );
    check(
      'the painted restored guest becomes visible without being recreated',
      await run(
        `!document.querySelector('webview').hasAttribute('data-browser-restoring-frame') && document.querySelector('webview').getWebContentsId()===${guestId}`,
      ),
    );
    await run(
      `document.querySelector('[data-workspace-tab-layout-root] [data-workspace-tab-anchor]').style.width=''`,
    );
    check(
      'returning in place removes floating chrome and indicators without recreating the page',
      await run(
        `!document.querySelector('[data-browser-floating-preview]') && !document.querySelector('[data-browser-floating-tab-placeholder]') && !document.querySelector('[data-browser-floating-tab-indicator]') && document.querySelector('webview').getWebContentsId()===${guestId}`,
      ),
    );
    await run('window.floatingBrowserFixture.open()');
    await wait(250);
    check(
      'the actual guest surface clips both bottom corners',
      await run(
        `(()=>{const surface=document.querySelector('[data-workspace-retained-surface]');const style=getComputedStyle(surface);const r=surface.getBoundingClientRect();return parseFloat(style.borderBottomLeftRadius)>0 && parseFloat(style.borderBottomRightRadius)>0 && style.overflow==='hidden' && [r.left+1,r.right-1].every(x=>!document.elementsFromPoint(x,r.bottom-1).some(el=>el.tagName==='WEBVIEW'))})()`,
      ),
    );
    check(
      'floating changes only geometry, not the webContents ID',
      guestId === (await run(`document.querySelector('webview').getWebContentsId()`)),
    );
    app.focus({ steal: true });
    window.focus();
    window.webContents.focus();
    await run("document.querySelector('.workspace-tools-resize-handle').focus()");
    await wait(200);
    const overlap = await run(
      `(()=>{const handle=document.querySelector('.workspace-tools-resize-handle');handle.focus();const line=handle.getBoundingClientRect();const preview=document.querySelector('[data-browser-floating-preview]').getBoundingClientRect();const x=line.x+line.width/2;return {body:document.elementFromPoint(x,preview.y+60)?.tagName,title:!!document.elementFromPoint(x,preview.y+16)?.closest('[data-floating-drag-handle]'),lit:getComputedStyle(handle,'::after').opacity}})()`,
    );
    check('the focused resize line is visible beneath the floating area', Number(overlap.lit) > 0);
    check(
      'the floating webpage paints and receives input above the divider',
      overlap.body === 'WEBVIEW',
    );
    check('the floating title paints and receives input above the divider', overlap.title);
    if (process.env.HEARTH_FLOATING_SCREENSHOT)
      require('node:fs').writeFileSync(
        process.env.HEARTH_FLOATING_SCREENSHOT,
        (await window.webContents.capturePage()).toPNG(),
      );
    const initial = await rect();
    await drag({ x: initial.x + 70, y: initial.y + 16 }, { x: 100, y: 120 });
    const moved = await rect();
    check('the preview can be dragged over the left Sidebar', moved.x < 224 && moved.x >= 16);
    for (const edge of ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw']) {
      await run('window.floatingBrowserFixture.reset()');
      await wait(100);
      const before = await rect();
      const from = {
        x: edge.includes('w')
          ? before.x
          : edge.includes('e')
            ? before.x + before.width
            : before.x + before.width / 2,
        y: edge.includes('n')
          ? before.y
          : edge.includes('s')
            ? before.y + before.height
            : before.y + before.height / 2,
      };
      const to = {
        x: from.x + (edge.includes('w') ? -20 : edge.includes('e') ? 20 : 0),
        y: from.y + (edge.includes('n') ? -20 : edge.includes('s') ? 20 : 0),
      };
      await drag(from, to);
      const after = await rect();
      check(
        `${edge} edge resizes with real pointer input`,
        Math.abs(
          after.width - before.width - (edge.includes('e') || edge.includes('w') ? 20 : 0),
        ) <= 1 &&
          Math.abs(
            after.height - before.height - (edge.includes('n') || edge.includes('s') ? 20 : 0),
          ) <= 1,
      );
    }
    const keyboardBefore = await rect();
    await run("document.querySelector('[data-floating-resize-edge=se]').focus()");
    window.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Right' });
    window.webContents.sendInputEvent({ type: 'keyUp', keyCode: 'Right' });
    await wait(100);
    check(
      'the corner resize handle supports keyboard input',
      Math.abs((await rect()).width - keyboardBefore.width - 10) <= 1,
    );
    check(
      'resizing preserves page state',
      await guest.executeJavaScript(
        'window.retainedMarker===42 && document.querySelector("input").value==="edited"',
      ),
    );
    window.setSize(600, 500);
    await wait(250);
    const resized = await rect();
    const bounds = await run('({width:innerWidth,height:innerHeight})');
    check(
      'window shrinking clamps the preview within application bounds',
      resized.x >= 16 &&
        resized.y >= 16 &&
        resized.x + resized.width <= bounds.width - 15 &&
        resized.y + resized.height <= bounds.height - 15,
    );
    await run('window.floatingBrowserFixture.close()');
    await wait(350);
    check(
      'restoring removes floating corner clipping',
      await run(
        `!document.querySelector('[data-workspace-retained-surface]').hasAttribute('data-workspace-floating-surface')`,
      ),
    );
    check(
      'restoring keeps the original webContents ID',
      guestId === (await run(`document.querySelector('webview').getWebContentsId()`)),
    );
    check(
      'restoring preserves edited page state',
      await guest.executeJavaScript(
        'window.retainedMarker===42 && document.querySelector("input").value==="edited"',
      ),
    );
    check(
      'the retained guest component mounts once',
      (await run('window.floatingBrowserFixture.mounts()')) === 1,
    );
    const restoredBounds = await run(
      `(()=>{const r=document.querySelector('[data-workspace-retained-surface]').getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height}})()`,
    );
    check(
      'restoring returns to the external layout anchor',
      restoredBounds.x === 248 &&
        restoredBounds.y === 64 &&
        restoredBounds.width === 520 &&
        restoredBounds.height === 520,
    );
    const normalHit = await run(
      `(()=>{const h=document.querySelector('.workspace-tools-resize-handle').getBoundingClientRect();return !!document.elementFromPoint(h.x+h.width/2,100)?.closest('.workspace-tools-resize-handle')})()`,
    );
    check('ordinary retained content remains below the resize handle', normalHit);
    await run(
      'window.floatingBrowserFixture.setBrowserVisible(false);window.floatingBrowserFixture.open()',
    );
    await wait(300);
    await run('window.floatingBrowserFixture.close()');
    await wait(350);
    check(
      'closing away from the Browser keeps restoration pending while its Tab is hidden',
      await run(
        `document.querySelector('webview').hasAttribute('data-browser-restoring-frame') && getComputedStyle(document.querySelector('[data-workspace-retained-surface]')).display==='none'`,
      ),
    );
    frameGate = new Promise((resolve) => {
      releaseFrame = resolve;
    });
    await run('window.floatingBrowserFixture.setBrowserVisible(true)');
    await wait(150);
    check(
      'returning to a hidden Browser Tab also hides stale pixels until frame confirmation',
      await run(`getComputedStyle(document.querySelector('webview')).opacity==='0'`),
    );
    releaseFrame();
    frameGate = Promise.resolve();
    await wait(150);
    check(
      'the later Tab return reveals the same painted guest',
      await run(
        `!document.querySelector('webview').hasAttribute('data-browser-restoring-frame') && document.querySelector('webview').getWebContentsId()===${guestId}`,
      ),
    );
    window.webContents.debugger.attach('1.3');
    await window.webContents.debugger.sendCommand('Emulation.setEmulatedMedia', {
      features: [{ name: 'prefers-reduced-motion', value: 'reduce' }],
    });
    await run('window.floatingBrowserFixture.open()');
    await wait(80);
    check(
      'reduced motion disables both floating animations',
      await run(
        `[document.querySelector('[data-browser-floating-preview]'),document.querySelector('[data-workspace-floating-surface]')].every(el=>getComputedStyle(el).animationName==='none')`,
      ),
    );
    await run('window.floatingBrowserFixture.close()');
    await wait(80);
    check(
      'reduced motion closes immediately without leaving a pending preview',
      await run(
        `!document.querySelector('[data-browser-floating-preview]') && !document.querySelector('[data-workspace-floating-surface]')`,
      ),
    );
    window.webContents.debugger.detach();
    await run(
      `import('/test/workspace-surface-mount.browser-test.tsx').then(m=>m.verifyWorkspaceSurfaceFirstMount())`,
    );
    check('the cold-mount surface geometry regression still passes', true);
    console.log(JSON.stringify({ passed: checks.length, checks }, null, 2));
    clearTimeout(timeout);
    app.exit(0);
  } catch (error) {
    console.error(error);
    console.log(JSON.stringify({ checks }));
    clearTimeout(timeout);
    app.exit(1);
  }
});
