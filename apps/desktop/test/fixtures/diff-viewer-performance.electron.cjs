require('../../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow } = require('electron');
// Run against the Vite fixture server. Timing is diagnostic, not a hardware-dependent pass threshold.
const fs = require('node:fs'),
  os = require('node:os'),
  path = require('node:path');
const profile = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-diff-perf-'));
app.setPath('userData', profile);
app.on('will-quit', () => fs.rmSync(profile, { recursive: true, force: true }));
app.whenReady().then(async () => {
  setTimeout(() => app.exit(2), 30000).unref();
  try {
    const win = new BrowserWindow({
      width: 1100,
      height: 900,
      webPreferences: { backgroundThrottling: false },
    });
    await win.loadURL('http://127.0.0.1:5197/test/fixtures/diff-viewer.html?stress');
    await new Promise((r) => setTimeout(r, 2500));
    win.webContents.debugger.attach('1.3');
    await win.webContents.debugger.sendCommand('Performance.enable');
    const results = [];
    for (let trial = 0; trial < 3; trial++) {
      const expand = await win.webContents.executeJavaScript(`(async()=>{
 const frames=[];let previous=performance.now();const start=previous;
 document.querySelector('button[aria-label="Expand all files"]').click();
 await new Promise(resolve=>{function frame(now){frames.push(now-previous);previous=now;if(now-start<1800)requestAnimationFrame(frame);else resolve();}requestAnimationFrame(frame);});
 return {maxFrame:Math.max(...frames),slowFrames:frames.filter(n=>n>25).length,mounted:document.querySelectorAll('diffs-container').length,reads:window.__diffReads};
})()`);
      await new Promise((r) => setTimeout(r, 600));
      const before = await win.webContents.debugger.sendCommand('Performance.getMetrics');
      const timing = await win.webContents.executeJavaScript(`(async()=>{
 const count=document.querySelectorAll('[data-diff-file]').length;
 const frames=[];let previous=performance.now();const start=previous;
 document.querySelector('button[aria-label="Collapse all files"]').click();
 await new Promise(resolve=>{function frame(now){frames.push(now-previous);previous=now;if(now-start<500)requestAnimationFrame(frame);else resolve();}requestAnimationFrame(frame);});
 return {count,frames:frames.length,maxFrame:Math.max(...frames),slowFrames:frames.filter(n=>n>25).length,remainingHeight:[...document.querySelectorAll('.t-acc-panel')].reduce((n,el)=>n+el.getBoundingClientRect().height,0)};
})()`);
      const after = await win.webContents.debugger.sendCommand('Performance.getMetrics');
      if (timing.count !== 40 || timing.remainingHeight !== 0)
        throw Error('The stress collection did not finish collapsing');
      const values = Object.fromEntries(before.metrics.map((m) => [m.name, m.value]));
      for (const m of after.metrics)
        if (
          ['LayoutDuration', 'RecalcStyleDuration', 'TaskDuration', 'LayoutCount'].includes(m.name)
        )
          timing[m.name] = m.value - values[m.name];
      if (expand.mounted !== 40 || expand.reads !== 40)
        throw Error('Expansion missed files or reread unchanged contents');
      results.push({ expand, collapse: timing });
    }
    console.log(JSON.stringify(results));
    app.exit(0);
  } catch (e) {
    console.error(e);
    app.exit(1);
  }
});
