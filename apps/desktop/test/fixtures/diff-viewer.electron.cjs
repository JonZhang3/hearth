require('../../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow } = require('electron');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
// Run with Electron against the Vite fixture server; this never uses the product profile.
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-diff-electron-'));
app.setPath('userData', profile);
app.on('will-quit', () => fs.rmSync(profile, { recursive: true, force: true }));
app.whenReady().then(async () => {
  const timeout = setTimeout(() => {
    console.error('Diff fixture timed out');
    app.exit(1);
  }, 30_000);
  timeout.unref();
  const win = new BrowserWindow({
    width: 1100,
    height: 900,
    show: true,
    webPreferences: { sandbox: true, contextIsolation: true, backgroundThrottling: false },
  });
  win.webContents.on('console-message', (_e, _level, message) => {
    if (/Error|error/.test(message)) console.log(message);
  });
  try {
    await win.loadURL(
      process.env.HEARTH_DIFF_FIXTURE_URL ?? 'http://127.0.0.1:5197/test/fixtures/diff-viewer.html',
    );
    win.focus();
    win.webContents.focus();
    const result = await win.webContents.executeJavaScript(`(async () => {
      const ready = () => [...document.querySelectorAll('diffs-container')].filter(el => el.shadowRoot?.querySelector('pre'));
      for(let i=0;i<100 && ready().length<2;i++) await new Promise(resolve=>setTimeout(resolve,50));
      if(ready().length !== 2) throw Error('Expected two rendered diffs, got '+ready().length);
      for(let i=0;i<100 && !ready()[1]?.shadowRoot.textContent.includes('new');i++) await new Promise(resolve=>setTimeout(resolve,50));
      const body = ready().map(el=>el.shadowRoot.textContent);
      if(!body[1].includes('new')) throw Error('Historical patch missing');
      const collapsed = document.querySelector('[title="src/collapsed.ts"]').closest('section').querySelector('button[aria-expanded]');
      collapsed.click();
      for(let i=0;i<100 && ready().length<3;i++) await new Promise(resolve=>setTimeout(resolve,50));
      if(ready().length!==3) throw Error('Collapsed card did not render');
      const disclosure = document.querySelector('[title="src/collapsed.ts"]').closest('section');
      const header = disclosure.querySelector('header');
      const panel = disclosure.querySelector('.t-acc-panel');
      await new Promise(resolve=>setTimeout(resolve,350));
      const expandedHeight = panel.getBoundingClientRect().height;
      header.querySelector('[title]').click();
      await new Promise(resolve=>setTimeout(resolve,60));
      const intermediateHeight = panel.getBoundingClientRect().height;
      if(!(intermediateHeight > 0 && intermediateHeight < expandedHeight)) throw Error('Collapse did not animate');
      await new Promise(resolve=>setTimeout(resolve,300));
      if(panel.getBoundingClientRect().height !== 0) throw Error('Collapsed panel left a border or height');
      if(getComputedStyle(header).borderBottomWidth !== '0px') throw Error('Collapsed header retained divider');
      header.click();
      await new Promise(resolve=>setTimeout(resolve,60));
      const openingHeight = panel.getBoundingClientRect().height;
      if(!(openingHeight > 0 && openingHeight < expandedHeight)) throw Error('Expand did not animate');
      await new Promise(resolve=>setTimeout(resolve,300));
      header.querySelector('button[aria-label="Copy path"]').click();
      await new Promise(resolve=>setTimeout(resolve,30));
      if(disclosure.dataset.open !== 'true') throw Error('Header action collapsed the file');
      [...document.querySelectorAll('button')].find(el=>el.textContent==='Large font').click();
      await new Promise(resolve=>requestAnimationFrame(resolve));
      const font = getComputedStyle(ready()[0].shadowRoot.querySelector('pre')).fontSize;
      if(font!=='20px') throw Error('Code font did not update: '+font);
      [...document.querySelectorAll('button')].find(el=>el.textContent==='Theme').click();
      await new Promise(resolve=>setTimeout(resolve,300));
      const result = {disclosure:true, diffs:ready().length, font, dark:document.documentElement.classList.contains('dark')};
      const click = label => [...document.querySelectorAll('button')].find(el=>el.textContent===label).click();
      click('Uncommitted');
      for(let i=0;i<100 && document.querySelectorAll('[data-diff-file]').length!==3;i++) await new Promise(resolve=>setTimeout(resolve,50));
      result.uncommitted = [...document.querySelectorAll('[data-diff-file]')].map(el=>el.dataset.diffFile);
      if(result.uncommitted.join(',')!=='staged:src/shared.ts,unstaged:src/shared.ts,untracked:src/new.ts') throw Error('Wrong uncommitted collection: '+result.uncommitted);
      const wait = async (predicate, description) => {
        for(let i=0;i<100;i++) { if(predicate()) return; await new Promise(resolve=>setTimeout(resolve,30)); }
        throw Error(description + ' active=' + document.activeElement?.outerHTML.slice(0,300) + ' tooltips=' + [...document.querySelectorAll('[data-slot=tooltip-trigger]')].map(el=>el.dataset.state).join(','));
      };
      const action = label => {
        const button = [...document.querySelectorAll('button')].find(el=>el.getAttribute('aria-label')===label);
        if(!button) throw Error('Missing action '+label);
        button.click();
      };
      const layout = value => ready().length && ready().every(el=>el.shadowRoot.querySelector('pre')?.dataset.diffType===value);
      click('Setting inline');
      await wait(()=>layout('single'), 'Setting did not change default layout');
      click('Setting split');
      await wait(()=>layout('split'), 'Setting did not update mounted diff');
      action('Switch to inline diff');
      await wait(()=>layout('single'), 'Toolbar did not change layout');
      click('Setting split');
      await wait(()=>layout('single'), 'Local layout override was lost');
      action('Expand all files');
      await wait(()=>document.querySelectorAll('[data-diff-file] button[aria-expanded=true]').length===3, 'Expand all failed');
      action('Collapse all files');
      await wait(()=>document.querySelectorAll('[data-diff-file] button[aria-expanded=true]').length===0, 'Collapse all failed');
      await wait(()=>document.querySelectorAll('[data-diff-file] diffs-container').length===0, 'Collapsed diffs remained subscribed to the virtualizer');
      const readsBeforeRefresh = window.__diffReads;
      action('Refresh changes');
      await new Promise(resolve=>setTimeout(resolve,150));
      if(document.querySelectorAll('[data-diff-file] button[aria-expanded=true]').length) throw Error('Refresh reset collapsed files');
      action('Jump to file');
      await wait(()=>document.querySelector('[cmdk-input]'), 'Jump menu did not open');
      const input = document.querySelector('[cmdk-input]');
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(input,'new.ts');
      input.dispatchEvent(new Event('input',{bubbles:true}));
      await wait(()=>[...document.querySelectorAll('[cmdk-item]')].filter(el=>!el.hidden).length===1,'Jump search failed');
      document.querySelector('[cmdk-item]').click();
      await wait(()=>document.querySelector('[data-diff-file="untracked:src/new.ts"] button[aria-expanded=true]'), 'Jump did not expand file');
      await wait(()=>window.__diffReads > readsBeforeRefresh, 'Refresh did not invalidate cached file contents');
      const menu = () => {
        const button=document.querySelector('button[aria-label="More diff options"]');
        button.click();
      };
      menu();
      await wait(()=>document.querySelector('[data-slot=context-menu-content]'),'Context menu did not open');
      [...document.querySelectorAll('[role=menuitemcheckbox]')].find(el=>el.textContent.includes('Ignore whitespace')).click();
      await wait(()=>document.body.textContent.includes('No visible differences after ignoring whitespace.'), 'Whitespace filter failed');
      menu();
      await wait(()=>document.querySelector('[role=menu]'),'Copy menu did not open');
      [...document.querySelectorAll('[role=menuitem]')].find(el=>el.textContent.includes('Copy git apply')).click();
      await wait(()=>document.documentElement.dataset.clipboard?.startsWith("git apply <<'HEARTH_PATCH'"), 'Copy command failed');
      await wait(()=>!document.querySelector('[role=menu]'), 'Menu did not close');
      document.activeElement.blur();
      await new Promise(resolve=>setTimeout(resolve,150));
      document.querySelector('button[aria-label="Refresh changes"]').focus();
      await wait(()=>document.querySelector('[role=tooltip]')?.textContent.includes('Refresh changes'), 'Keyboard tooltip did not open');
      document.activeElement.blur();
      result.toolbar = 'settings, overrides, expand/collapse, refresh, search, whitespace, copy, tooltip';
      click('Commit');
      for(let i=0;i<100 && !document.querySelector('[data-diff-file=\"commit:src/commit-two.ts\"]');i++) await new Promise(resolve=>setTimeout(resolve,50));
      result.commit = [...document.querySelectorAll('[data-diff-file]')].map(el=>el.dataset.diffFile);
      if(result.commit.join(',')!=='commit:src/commit-one.ts,commit:src/commit-two.ts') throw Error('Wrong commit collection');
      await wait(()=>ready().some(el=>el.shadowRoot.querySelector('[data-diff-span]')), 'Word differences were not rendered');
      menu(); await wait(()=>document.querySelector('[role=menu]'), 'Word menu missing');
      [...document.querySelectorAll('[role=menuitemcheckbox]')].find(el=>el.textContent.includes('Word-level')).click();
      await wait(()=>ready().every(el=>!el.shadowRoot.querySelector('[data-diff-span]')), 'Word differences did not turn off');
      menu(); await wait(()=>document.querySelector('[role=menu]'), 'Full file menu missing');
      [...document.querySelectorAll('[role=menuitemcheckbox]')].find(el=>el.textContent.includes('Show full files')).click();
      await wait(()=>ready().some(el=>[...el.shadowRoot.querySelectorAll('[data-line]')].some(line=>line.textContent.includes('unchanged context 0'))), 'Full file did not expand context');
      action('Disable word wrap');
      await wait(()=>ready().every(el=>el.shadowRoot.querySelector('pre').dataset.overflow==='scroll'), 'Word wrap did not update');
      result.displayOptions = 'word-level, full file, wrap';
      return result;
    })()`);
    win.setSize(640, 800);
    await new Promise((resolve) => setTimeout(resolve, 200));
    const narrow = await win.webContents.executeJavaScript(`(() => {
      const toolbar = document.querySelector('[role=toolbar]');
      return toolbar.scrollWidth <= toolbar.clientWidth && [...toolbar.querySelectorAll('button')].every(button => button.getBoundingClientRect().right <= window.innerWidth);
    })()`);
    if (!narrow) throw Error('Toolbar overflows narrow window');
    result.narrow = true;
    const preserved = await win.webContents.executeJavaScript(`(async () => {
      const scroller = document.querySelector('[data-workspace-tab-anchor] .app-scrollbar');
      scroller.scrollTop = 400;
      await new Promise(resolve=>setTimeout(resolve,100));
      const previous = scroller.scrollTop;
      [...document.querySelectorAll('button')].find(button=>button.textContent==='Theme').click();
      await new Promise(resolve=>setTimeout(resolve,300));
      const preserved = Math.abs(scroller.scrollTop - previous) < 2;
      scroller.scrollTop = 0;
      return preserved && !document.documentElement.classList.contains('dark');
    })()`);
    if (!preserved) throw Error('Snapshot refresh changed the scroll position');
    result.snapshotScroll = true;

    if (process.env.HEARTH_DIFF_SCREENSHOT)
      fs.writeFileSync(
        process.env.HEARTH_DIFF_SCREENSHOT,
        (await win.webContents.capturePage()).toPNG(),
      );
    console.log('HEARTH_PIERRE_DIFF_OK', JSON.stringify(result));
    app.exit(0);
  } catch (error) {
    console.error(error);
    app.exit(1);
  }
});
