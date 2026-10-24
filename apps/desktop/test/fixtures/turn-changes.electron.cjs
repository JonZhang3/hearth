require('../../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow } = require('electron');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-turn-ui-'));
app.setPath('userData', profile);
app.on('will-quit', () => fs.rmSync(profile, { recursive: true, force: true }));
app.whenReady().then(async () => {
  setTimeout(() => app.exit(2), 30000).unref();
  try {
    const win = new BrowserWindow({
      width: 800,
      height: 700,
      webPreferences: { backgroundThrottling: false },
    });
    await win.loadURL('http://127.0.0.1:5197/test/fixtures/turn-changes.html');
    await new Promise((r) => setTimeout(r, 2200));
    await win.webContents.executeJavaScript("document.documentElement.classList.remove('dark')");
    fs.writeFileSync('/tmp/hearth-turn-initial.png', (await win.webContents.capturePage()).toPNG());
    console.log(
      await win.webContents.executeJavaScript(
        `JSON.stringify([...document.querySelectorAll('button')].map(b=>[b.title,b.getAttribute('aria-label'),b.textContent]))`,
      ),
    );
    const result = await win.webContents.executeJavaScript(`(async()=>{
 const wait=async(fn)=>{for(let i=0;i<80;i++){if(fn())return;await new Promise(r=>setTimeout(r,30));}throw Error('Timed out');};
 await wait(()=>document.querySelectorAll('section').length===2);
 const single=document.querySelector('section');if(single.textContent.includes('−0'))throw Error('Zero stats still visible');
 if(!single.querySelector('use')?.getAttribute('href').startsWith('#hearth-file-type-'))throw Error('Not using shared file sprite');
 const header=single.querySelector('header');
 const disclosure=header.querySelector('button[aria-expanded]');
 const body=document.getElementById(disclosure.getAttribute('aria-controls'));
 if(getComputedStyle(header).backgroundColor===getComputedStyle(single).backgroundColor)throw Error('Header lacks distinct background');
 const parentWidth=single.parentElement.clientWidth-parseFloat(getComputedStyle(single.parentElement).paddingLeft)-parseFloat(getComputedStyle(single.parentElement).paddingRight);
 if(Math.abs(single.getBoundingClientRect().width-parentWidth)>1)throw Error('Card is not full width');
 disclosure.click();await wait(()=>body.hidden);
 disclosure.click();await wait(()=>!body.hidden);
 const multi=document.querySelectorAll('section')[1];
 if(!multi.querySelector('header').textContent.includes('部分变更'))throw Error('Partial statistics are not labeled');
 multi.querySelector('button[title="apps/desktop/src/renderer/features/chat"]').click();
 await wait(()=>!multi.querySelector('button[title$="chat-view.tsx"]'));
 multi.querySelector('button[aria-label="展开所有文件夹"]').click();
 await wait(()=>multi.querySelector('button[title$="chat-view.tsx"]'));
 multi.querySelector('button[title$="chat-view.tsx"]').click();
 await wait(()=>document.documentElement.dataset.openedDiff);
 const file=JSON.parse(document.documentElement.dataset.openedDiff);if(file.source.path!=='apps/desktop/src/renderer/features/chat/chat-view.tsx')throw Error('Wrong file');
 single.querySelector('button[aria-label="查看变更"]').click();
 await wait(()=>JSON.parse(document.documentElement.dataset.openedDiff).expandAll===true);
 if(body.hidden)throw Error('Action button toggled the header');
 window.setTurnPhase('collecting',true);
 await wait(()=>!document.querySelector('[data-turn-changes="single"]'));
 if(!document.querySelector('[data-turn-changes="multiple"]'))throw Error('Historical card disappeared');
 window.setTurnPhase('finalizing',false);
 await new Promise(r=>setTimeout(r,100));
 if(document.querySelector('[data-turn-changes="single"]'))throw Error('Card appeared before capture settled');
 window.setTurnPhase('settled',true);
 await new Promise(r=>setTimeout(r,100));
 if(document.querySelector('[data-turn-changes="single"]'))throw Error('Card appeared while response was streaming');
 window.setTurnPhase('settled',false);
 await wait(()=>document.querySelector('[data-turn-changes="single"]'));
 if(document.querySelectorAll('[data-turn-changes="single"]').length!==1)throw Error('Duplicate card');
 const reads=Number(document.documentElement.dataset.summaryReads);
 document.getElementById('unrelated-update').click();
 await new Promise(r=>setTimeout(r,80));
 if(Number(document.documentElement.dataset.summaryReads)!==reads)throw Error('Unrelated turn reloaded summaries');
 document.getElementById('late-edit').click();
 await wait(()=>Number(document.documentElement.dataset.summaryReads)===reads+1);
 document.getElementById('late-edit').click();
 await wait(()=>document.querySelector('[data-turn-changes="single"]').textContent.includes('+3'));
 await new Promise(r=>setTimeout(r,250));
 if(!document.querySelector('[data-turn-changes="single"]').textContent.includes('+3'))throw Error('Stale summary replaced late edit');
 if(Number(document.documentElement.dataset.summaryReads)!==reads+2)throw Error('Unchanged turn reloaded');
 return {cards:2,sharedIcons:true,folderToggle:true,fileNavigation:true,fullDiff:true,lateEvidence:true,staleRequest:true,completionGate:true};
})()`);
    fs.writeFileSync('/tmp/hearth-turn-light.png', (await win.webContents.capturePage()).toPNG());
    await win.webContents.executeJavaScript(`document.documentElement.classList.add('dark')`);
    win.setSize(420, 700);
    await new Promise((r) => setTimeout(r, 200));
    const overflow = await win.webContents.executeJavaScript(
      `document.documentElement.scrollWidth>innerWidth`,
    );
    if (overflow) throw Error('Narrow overflow');
    fs.writeFileSync('/tmp/hearth-turn-narrow.png', (await win.webContents.capturePage()).toPNG());
    console.log('HEARTH_TURN_UI_OK', JSON.stringify(result));
    app.exit(0);
  } catch (e) {
    console.error(e);
    app.exit(1);
  }
});
