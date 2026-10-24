require('./require-window-tests.cjs')();
// Runs a real PTY/utilityProcess/rendering smoke test without opening the user's application data.
const path = require('node:path');
const os = require('node:os');
const cp = require('node:child_process');
if (!process.versions.electron) {
  const root = path.resolve(__dirname, '..');
  const directory = require('node:fs').mkdtempSync(
    path.join(os.tmpdir(), 'hearth-terminal-render-'),
  );
  const entry = path.join(directory, 'renderer.ts');
  require('node:fs').writeFileSync(
    entry,
    [
      ['TerminalOutputScheduler', 'terminal-output-scheduler'],
      ['TerminalInputQueue', 'terminal-input'],
      ['presentTerminalSurface', 'terminal-compatibility'],
      ['watchTerminalContextLoss', 'terminal-compatibility'],
    ]
      .map(
        ([name, file]) =>
          `export { ${name} } from ${JSON.stringify(path.join(root, 'apps/desktop/src/renderer/features/terminal', file))};`,
      )
      .join('\n'),
  );
  cp.execFileSync('bun', [
    'build',
    entry,
    '--target=browser',
    '--format=esm',
    '--outfile',
    path.join(directory, 'renderer.mjs'),
  ]);
  cp.execFileSync('bun', [
    'build',
    path.join(root, 'scripts/fixtures/terminal-render-runtime.ts'),
    '--target=node',
    '--format=cjs',
    '--outfile',
    path.join(directory, 'runtime.cjs'),
  ]);
  const electron = require(path.join(root, 'apps/desktop/node_modules/electron'));
  const result = cp.spawnSync(electron, [__filename], {
    cwd: root,
    stdio: 'inherit',
    env: {
      ...process.env,
      HEARTH_TEST_OUTPUT: directory,
      HEARTH_TEST_NODE: process.execPath,
      HEARTH_TEST_PRODUCER: path.join(root, 'scripts/fixtures/terminal-scroll-producer.cjs'),
      HEARTH_TEST_PTY_MODULE: path.join(root, 'packages/runtime/node_modules/node-pty'),
    },
  });
  console.log(`Artifacts: ${directory}`);
  process.exit(result.status ?? 1);
}
const { app, BrowserWindow, ipcMain, utilityProcess } = require('electron');
const directory = process.env.HEARTH_TEST_OUTPUT;
const fs = require('node:fs');
const root = process.cwd();
const watchdog = setTimeout(() => {
  child?.kill();
  app.exit(1);
}, 30000);
let child;
const pending = new Map();
let id = 0;
ipcMain.handle(
  'test:write',
  (_e, data) =>
    new Promise((resolve) => {
      pending.set(++id, resolve);
      child.postMessage({ kind: 'write', id, data });
    }),
);
app
  .whenReady()
  .then(async () => {
    const win = new BrowserWindow({
      show: true,
      width: 1000,
      height: 700,
      title: 'Terminal rendering verification',
      webPreferences: {
        nodeIntegration: true,
        contextIsolation: false,
        backgroundThrottling: false,
      },
    });
    await win.loadURL('about:blank');
    child = utilityProcess.fork(path.join(directory, 'runtime.cjs'));
    child.on('message', (msg) => {
      if (msg.kind === 'ack') {
        pending.get(msg.id)?.();
        pending.delete(msg.id);
      } else win.webContents.send('test:data', msg);
    });
    const result = await win.webContents.executeJavaScript(`(async()=>{
 const {ipcRenderer}=require('electron'); const {Terminal}=require(${JSON.stringify(root + '/apps/desktop/node_modules/@xterm/xterm')});
 const {WebglAddon}=require(${JSON.stringify(root + '/apps/desktop/node_modules/@xterm/addon-webgl')});
 const style=document.createElement('style'); style.textContent=require('fs').readFileSync(${JSON.stringify(root + '/apps/desktop/node_modules/@xterm/xterm/css/xterm.css')},'utf8');document.head.append(style);
 const helpers=await import(URL.createObjectURL(new Blob([${JSON.stringify(fs.readFileSync(path.join(directory, 'renderer.mjs'), 'utf8'))}],{type:'text/javascript'})));
 const host=document.createElement('div');document.body.append(host);
 const terminal=new Terminal({cols:100,rows:30,fontSize:14});terminal.open(host);
 const scheduler=new helpers.TerminalOutputScheduler(terminal,{isVisible:()=>true,onFailure:error=>{throw error}});
 let expectedRow=0;
 const input=new helpers.TerminalInputQueue((_id,data)=>{for(const match of data.matchAll(/\\x1b\\[<(64|65);/g))expectedRow+=match[1]==='65'?1:-1;return ipcRenderer.invoke('test:write',data)},()=>true,error=>{throw error},4);
 const inputSubscription=terminal.onData(data=>input.enqueue('test',data));
 let received=0;const parseTimes=[];const latencies=[];let gestureAt=0;
 ipcRenderer.on('test:data',(_e,msg)=>{received++;parseTimes.push(msg.parseMs);scheduler.write(msg.data)});
 terminal.onRender(()=>{if(gestureAt){latencies.push(performance.now()-gestureAt);gestureAt=0}});
 const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));
 await sleep(500);
 const results=[];
 for(const gpu of [false,true]){
  let addon;let unwatch;let contextLost=false;if(gpu){addon=new WebglAddon();const lost=()=>{if(contextLost)return;contextLost=true;addon.dispose();helpers.presentTerminalSurface(terminal)};addon.onContextLoss(lost);unwatch=helpers.watchTerminalContextLoss(host,lost);terminal.loadAddon(addon);terminal.refresh(0,29);await sleep(100)}
  latencies.length=0;parseTimes.length=0;received=0;
  for(let i=0;i<80;i++){
   const rect=terminal.element.querySelector('.xterm-screen').getBoundingClientRect();
   gestureAt=performance.now();terminal.element.dispatchEvent(new WheelEvent('wheel',{bubbles:true,cancelable:true,clientX:rect.x+30,clientY:rect.y+30,deltaMode:0,deltaY:(i<40?1:-1)*rect.height/30*2}));
   await sleep(24);
  }
  await input.waitForDrain();await sleep(100);await scheduler.flush();
  const percentile=(values,p)=>values.length?[...values].sort((a,b)=>a-b)[Math.min(values.length-1,Math.floor(values.length*p))]:null;
  gestureAt=0;
  // Exercise a fast pixel stream with legacy wheelDeltaY present, as Chromium supplies it.
  const burstCosts=[];const burstGaps=[];let burstRow=0;let maximumRow=0;let lastDraw=performance.now();let inputCallbacks=0;
  const countInput=terminal.onData(()=>inputCallbacks++);
  const observeBurst=terminal.onRender(()=>{
    const row=Number(terminal.buffer.active.getLine(0)?.translateToString(true).match(/^Row (-?\\d+)/)?.[1]);
    if(Number.isFinite(row) && row!==burstRow){const now=performance.now();burstGaps.push(now-lastDraw);lastDraw=now;burstRow=row;maximumRow=Math.max(maximumRow,row)}
  });
  const burstRect=terminal.element.querySelector('.xterm-screen').getBoundingClientRect();
  for(let i=0;i<120;i++){
    const start=performance.now();
    terminal.element.dispatchEvent(new WheelEvent('wheel',{bubbles:true,cancelable:true,clientX:burstRect.x+30,clientY:burstRect.y+30,deltaMode:0,deltaY:(i<60?1:-1)*burstRect.height/terminal.rows*80}));
    await Promise.resolve();burstCosts.push(performance.now()-start);await sleep(4);
  }
  await input.waitForDrain();await sleep(100);await scheduler.flush();
  observeBurst.dispose();countInput.dispose();
  const burst={events:120,inputCallbacks,renderSamples:burstGaps.length,maximumRow,finalRow:burstRow,expectedRow,maxFrameGapMs:Math.max(...burstGaps),inputP95:percentile(burstCosts,.95)};
  host.style.display='none';await sleep(50);terminal.resize(90,28);host.style.display='';helpers.presentTerminalSurface(terminal);await sleep(100);
  results.push({gpu,burst,reportsReceived:received,renderSamples:latencies.length,renderP50:percentile(latencies,.5),renderP95:percentile(latencies,.95),runtimeParseP95:percentile(parseTimes,.95),screen:terminal.buffer.active.getLine(0)?.translateToString(true),canvas:!!host.querySelector('canvas')});
  if(addon){
    const canvas=[...host.querySelectorAll('canvas')].find(canvas=>canvas.getContext('webgl2'));
    const extension=canvas?.getContext('webgl2')?.getExtension('WEBGL_lose_context');
    if(extension){extension.loseContext();await sleep(100)}
    unwatch?.();if(!contextLost)addon.dispose();
    terminal.refresh(0,27);await sleep(50);
    results[results.length-1].contextLossRecovered=contextLost && !host.querySelector('canvas');
    results[results.length-1].lossDiagnostics={extension:!!extension,contextLost,canvases:host.querySelectorAll('canvas').length};
  }
 }
 inputSubscription.dispose();input.dispose();scheduler.dispose();return results;
})()`);
    console.log(JSON.stringify(result));
    fs.writeFileSync(path.join(directory, 'results.json'), JSON.stringify(result, null, 2));
    const screenshot = await win.webContents.capturePage();
    fs.writeFileSync(path.join(directory, 'terminal.png'), screenshot.toPNG());
    child.postMessage({ kind: 'stop' });
    const valid = result.every(
      (item) =>
        item.renderSamples >= 30 &&
        item.screen.startsWith('Row ' + item.burst.expectedRow + ' ') &&
        item.renderP95 < 50 &&
        item.burst.inputCallbacks > 0 &&
        item.burst.inputCallbacks <= item.burst.events &&
        item.burst.renderSamples >= 15 &&
        item.burst.maximumRow >= 45 &&
        item.burst.finalRow === item.burst.expectedRow &&
        item.burst.maxFrameGapMs < 100 &&
        (!item.gpu || item.contextLossRecovered),
    );
    app.exit(valid ? 0 : 1);
  })
  .catch((e) => {
    console.error(e);
    child?.kill();
    app.exit(1);
  });
