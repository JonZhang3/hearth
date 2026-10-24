require('../../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow } = require('electron');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-diff-regressions-'));
app.setPath('userData', profile);
app.on('will-quit', () => fs.rmSync(profile, { recursive: true, force: true }));
app.whenReady().then(async () => {
  setTimeout(() => app.exit(2), 45000).unref();
  const win = new BrowserWindow({
    width: 1100,
    height: 700,
    webPreferences: { backgroundThrottling: false },
  });
  try {
    await win.loadURL('http://127.0.0.1:5197/test/fixtures/diff-viewer.html?markdown');
    await win.webContents.executeJavaScript(`(async () => {
      const wait = async (fn) => { for(let i=0;i<100;i++){if(fn())return;await new Promise(r=>setTimeout(r,40));}throw Error('Markdown state timed out'); };
      await wait(()=>document.querySelector('[data-markdown-fixture] pre'));
      const pre=()=>document.querySelector('[data-markdown-fixture] pre');
      const toggle=()=>document.querySelector('[data-markdown-fixture] button[aria-pressed]');
      const remount=()=>[...document.querySelectorAll('button')].find(b=>b.textContent==='Remount markdown').click();
      pre().scrollLeft=180;
      await new Promise(r=>setTimeout(r,100));
      remount(); await new Promise(r=>setTimeout(r,100));
      if(pre().scrollLeft!==180)throw Error('Markdown horizontal scroll reset');
      toggle().click();await wait(()=>toggle().getAttribute('aria-pressed')==='true');
      remount();await new Promise(r=>setTimeout(r,100));
      if(toggle().getAttribute('aria-pressed')!=='true')throw Error('Markdown wrap reset');
    })()`);
    console.log('Markdown state preserved');
    await win.loadURL('http://127.0.0.1:5197/test/fixtures/diff-viewer.html?navigation');
    await win.webContents.executeJavaScript(`(async()=>{
      const wait=async(fn,label)=>{for(let i=0;i<120;i++){if(fn())return;await new Promise(r=>setTimeout(r,30));}throw Error(label);};
      await wait(()=>document.querySelector('diffs-container')?.shadowRoot?.querySelector('[data-line]'),'Navigation diff unavailable');
      const next=()=>document.querySelector('button[aria-label="Next change"]');
      const scroller=()=>document.querySelector('.app-scrollbar');
      const check=async()=>{
        await wait(()=>next()&&!next().disabled,'Navigation unavailable');
        next().click();await new Promise(r=>setTimeout(r,80));
        next().click();
        await wait(()=>scroller().scrollTop>2000,'Navigation matched an old line with the same number');
        await wait(()=>{
          const root=document.querySelector('diffs-container').shadowRoot;
          const row=root.querySelector('[data-additions] [data-line="21"], [data-unified] [data-line="21"]:not([data-line-type="change-deletion"])');
          if(!row)return false;
          const bounds=row.getBoundingClientRect(),viewport=scroller().getBoundingClientRect();
          return bounds.top>=viewport.top&&bounds.top<viewport.bottom;
        },'Target hunk was not revealed');
      };
      await check();
      [...document.querySelectorAll('button')].find(b=>b.textContent==='Setting split').click();
      await new Promise(r=>setTimeout(r,200));
      await check();
    })()`);
    console.log('Side-aware hunk navigation preserved');
    await win.loadURL('http://127.0.0.1:5197/test/fixtures/diff-viewer.html');
    await win.webContents.executeJavaScript(`(async()=>{
      for(let i=0;i<100&&!document.querySelector('diffs-container');i++)await new Promise(r=>setTimeout(r,40));
      [...document.querySelectorAll('button')].find(b=>b.textContent==='Commit').click();
      for(let i=0;i<100&&!document.querySelector('[data-diff-file="commit:src/commit-two.ts"] diffs-container');i++)await new Promise(r=>setTimeout(r,40));
      await new Promise(r=>setTimeout(r,300));
      document.querySelector('[data-diff-file="commit:src/commit-two.ts"] button').focus();
    })()`);
    win.focus();
    win.webContents.focus();
    win.webContents.sendInputEvent({
      type: 'keyDown',
      keyCode: 'f',
      modifiers: [process.platform === 'darwin' ? 'meta' : 'control'],
    });
    win.webContents.sendInputEvent({
      type: 'keyUp',
      keyCode: 'f',
      modifiers: [process.platform === 'darwin' ? 'meta' : 'control'],
    });
    await win.webContents.executeJavaScript(`(async()=>{
      const wait=async(fn,label)=>{for(let i=0;i<100;i++){if(fn())return;await new Promise(r=>setTimeout(r,40));}throw Error(label+' '+document.querySelector('[role=search]')?.textContent+' '+[...document.querySelectorAll('diffs-container')].map(n=>JSON.stringify({selected:[...n.shadowRoot.querySelectorAll('[data-line][data-selected-line]')].map(l=>l.getAttribute('data-line')),lines:[...n.shadowRoot.querySelectorAll('[data-line]')].map(l=>l.getAttribute('data-line')).slice(-6)})).join(','));};
      await wait(()=>document.querySelector('[role=search] input'),'Find shortcut failed');
      const input=document.querySelector('[role=search] input');
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(input,'unchanged context 39');
      input.dispatchEvent(new Event('input',{bubbles:true}));
      await wait(()=>document.querySelector('[role=search]').textContent.includes('1/2'),'Missing full-file search results');
      const selected=line=>document.querySelector('[data-diff-file="commit:src/commit-two.ts"] diffs-container')?.shadowRoot.querySelector('[data-line="'+line+'"][data-selected-line]');
      await wait(()=>selected(40),'First context match not revealed');
      document.querySelectorAll('[role=search] button')[1].click();
      await wait(()=>selected(84),'Off-screen context match not revealed');
      document.querySelectorAll('[role=search] button')[0].click();
      await wait(()=>selected(40),'Previous match failed');
      document.querySelector('[role=search] button:last-child').click();
      await wait(()=>!document.querySelector('[role=search]'),'Find did not close');
      const click=label=>[...document.querySelectorAll('button')].find(b=>b.textContent===label).click();
      const scroller=()=>document.querySelector('[data-workspace-tab-anchor] .app-scrollbar');
      document.querySelector('button[aria-label="More diff options"]').click();
      await wait(()=>document.querySelector('[role=menuitemcheckbox]'),'Full file menu unavailable');
      [...document.querySelectorAll('[role=menuitemcheckbox]')].find(b=>b.textContent.includes('Show full files')).click();
      await wait(()=>scroller().scrollHeight>scroller().clientHeight+400,'Full file contents did not expand');
      await wait(()=>!document.querySelector('[data-diff-pending=true]'),'Diff did not settle');
      scroller().scrollTop=300;
      await new Promise(r=>setTimeout(r,100));
      const saved=scroller().scrollTop;
      if(saved<100)throw Error('Fixture could not scroll');
      click('Hide diff');
      await wait(()=>!document.querySelector('[data-workspace-tab-anchor]'),'Diff did not unmount');
      click('Restore diff');
      await wait(()=>scroller() && Math.abs(scroller().scrollTop-saved)<3,'Remount did not restore scroll');
      click('Hide diff');
      await wait(()=>!document.querySelector('[data-workspace-tab-anchor]'),'Second unmount failed');
      click('Select first commit file');
      click('Restore diff');
      await wait(()=>scroller() && !document.querySelector('[data-diff-pending=true]') && scroller().scrollTop<40,'Explicit file navigation restored stale scroll');
      await new Promise(r=>setTimeout(r,750));
      if(scroller().scrollTop>=40)throw Error('Deferred restore overrode explicit navigation');
    })()`);
    console.log('HEARTH_DIFF_REGRESSIONS_OK');
    app.exit(0);
  } catch (error) {
    console.error(error);
    app.exit(1);
  }
});
