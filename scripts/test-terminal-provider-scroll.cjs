require('./require-window-tests.cjs')();
// Isolated real CLI verification: synthetic history, inert API credentials, no prompts or hooks.
const fs = require('node:fs');
const path = require('node:path');
const cp = require('node:child_process');
const os = require('node:os');
const crypto = require('node:crypto');
const root = path.resolve(__dirname, '..');
if (!process.versions.electron) {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-provider-scroll-'));
  const config = path.join(directory, 'config');
  const workspace = path.join(fs.realpathSync(directory), 'workspace');
  fs.mkdirSync(workspace);
  fs.mkdirSync(config);
  const sessionId = crypto.randomUUID();
  const project = path.join(config, 'projects', workspace.replace(/[^a-zA-Z0-9]/g, '-'));
  fs.mkdirSync(project, { recursive: true });
  const turns = Number(process.env.HEARTH_TEST_TURNS || 1200);
  const records = [];
  let parent = null;
  for (let turn = 0; turn < turns; turn++)
    for (const role of ['user', 'assistant']) {
      const uuid = crypto.randomUUID();
      const content =
        role === 'user'
          ? `Test question ${turn}`
          : Array.from(
              { length: 30 },
              (_, row) =>
                `SCROLL_MARKER_${String(turn * 30 + row).padStart(5, '0')} Synthetic terminal benchmark text for line ${row}.`,
            ).join('\n');
      records.push({
        parentUuid: parent,
        isSidechain: false,
        userType: 'external',
        cwd: workspace,
        sessionId,
        version: '2.1.300',
        gitBranch: '',
        type: role,
        uuid,
        timestamp: new Date().toISOString(),
        message:
          role === 'user'
            ? { role, content }
            : {
                id: 'msg_' + uuid,
                type: 'message',
                role,
                model: 'claude-sonnet-4-6',
                content: [{ type: 'text', text: content }],
                stop_reason: 'end_turn',
                stop_sequence: null,
                usage: { input_tokens: 1, output_tokens: 1 },
              },
      });
      parent = uuid;
    }
  fs.writeFileSync(
    path.join(project, sessionId + '.jsonl'),
    records.map((x) => JSON.stringify(x)).join('\n') + '\n',
  );
  fs.writeFileSync(
    path.join(config, '.claude.json'),
    JSON.stringify({
      hasCompletedOnboarding: true,
      theme: 'dark',
      projects: { [workspace]: { hasTrustDialogAccepted: true } },
    }),
  );
  const executable = process.env.HEARTH_TEST_CLAUDE || path.join(os.homedir(), '.local/bin/claude');
  const manifest = {
    executable,
    args: [
      '--bare',
      '--resume',
      sessionId,
      '--settings',
      JSON.stringify({ disableAllHooks: true }),
      '--strict-mcp-config',
    ],
    cwd: workspace,
    env: {
      PATH: process.env.PATH,
      HOME: os.homedir(),
      LANG: 'en_US.UTF-8',
      TERM: 'xterm-256color',
      COLORTERM: 'truecolor',
      CLAUDE_CONFIG_DIR: config,
      ANTHROPIC_API_KEY: 'test-local-no-api',
      ANTHROPIC_BASE_URL: 'http://127.0.0.1:9',
      CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: '1',
      DISABLE_AUTOUPDATER: '1',
      CLAUDE_CODE_NO_FLICKER: '1',
    },
  };
  fs.writeFileSync(path.join(directory, 'provider.json'), JSON.stringify(manifest));
  const helperDirectory = path.join(root, 'apps/desktop/src/renderer/features/terminal');
  fs.writeFileSync(
    path.join(directory, 'renderer.ts'),
    ['terminal-input', 'terminal-output-scheduler', 'terminal-compatibility']
      .map((file) => `export * from ${JSON.stringify(path.join(helperDirectory, file))};`)
      .join('\n'),
  );
  for (const [entry, output, target, format] of [
    [path.join(directory, 'renderer.ts'), 'renderer.mjs', 'browser', 'esm'],
    [
      path.join(root, 'scripts/fixtures/terminal-provider-scroll-runtime.ts'),
      'runtime.cjs',
      'node',
      'cjs',
    ],
  ])
    cp.execFileSync('bun', [
      'build',
      entry,
      '--target=' + target,
      '--format=' + format,
      '--outfile',
      path.join(directory, output),
    ]);
  fs.writeFileSync(
    path.join(directory, 'build.json'),
    JSON.stringify(
      {
        createdAt: new Date().toISOString(),
        cli: cp.execFileSync(executable, ['--version'], { encoding: 'utf8' }).trim(),
        revision: cp
          .execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' })
          .trim(),
        sourceHash: crypto
          .createHash('sha256')
          .update(fs.readFileSync(path.join(directory, 'renderer.mjs')))
          .digest('hex'),
        turns,
      },
      null,
      2,
    ),
  );
  const electron = require(path.join(root, 'apps/desktop/node_modules/electron'));
  const env = {
    ...process.env,
    HEARTH_TEST_OUTPUT: directory,
    HEARTH_TEST_PROVIDER_CONFIG: path.join(directory, 'provider.json'),
    HEARTH_TEST_PTY_MODULE: path.join(root, 'packages/runtime/node_modules/node-pty'),
    HEARTH_TEST_TURNS: String(turns),
  };
  delete env.ELECTRON_RUN_AS_NODE;
  const result = cp.spawnSync(electron, [__filename], { cwd: root, env, stdio: 'inherit' });
  console.log('Artifacts:', directory);
  process.exit(result.status ?? 1);
}
const { app, BrowserWindow, ipcMain, utilityProcess } = require('electron');
const directory = process.env.HEARTH_TEST_OUTPUT;
let child;
const pending = new Map();
let id = 0;
const watchdog = setTimeout(() => {
  child?.kill();
  app.exit(1);
}, 90000);
ipcMain.handle(
  'test:write',
  (_event, data) =>
    new Promise((resolve) => {
      pending.set(++id, resolve);
      child.postMessage({ kind: 'write', id, data });
    }),
);
ipcMain.on('test:start', () => child.postMessage({ kind: 'start' }));
ipcMain.on('test:output-ack', (_event, data) => child.postMessage({ kind: 'output-ack', ...data }));
app
  .whenReady()
  .then(async () => {
    const win = new BrowserWindow({
      show: true,
      width: 1200,
      height: 850,
      title: 'Terminal scroll verification — ' + path.basename(directory),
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
      } else win.webContents.send('test:event', msg);
    });
    const results = await win.webContents.executeJavaScript(`(async()=>{
    const {ipcRenderer}=require('electron');
    const {Terminal}=require(${JSON.stringify(root + '/apps/desktop/node_modules/@xterm/xterm')});
    const {WebglAddon}=require(${JSON.stringify(root + '/apps/desktop/node_modules/@xterm/addon-webgl')});
    const helpers=await import(URL.createObjectURL(new Blob([${JSON.stringify(fs.readFileSync(path.join(directory, 'renderer.mjs'), 'utf8'))}],{type:'text/javascript'})));
    const style=document.createElement('style');style.textContent=require('fs').readFileSync(${JSON.stringify(root + '/apps/desktop/node_modules/@xterm/xterm/css/xterm.css')},'utf8');document.head.append(style);
    document.body.style.background='#111';
    const host=document.createElement('div');document.body.append(host);
    const terminal=new Terminal({cols:110,rows:36,fontSize:14});terminal.open(host);helpers.suppressTerminalProtocolReplies(terminal);terminal.loadAddon(new WebglAddon());
    let failure;let bytes=0;let sentReports=0;let runtimeMax=0;let active=false;let samples=[];let started=0;let previousAt=0;let lastMarker;let latestInput=0;let latencies=[];let runtimeSamples=[];let queueSamples=[];
    const input=new helpers.TerminalInputQueue((_id,data)=>{sentReports+=(data.match(/\\x1b\\[<6[45];/g)||[]).length;return ipcRenderer.invoke('test:write',data)},()=>true,error=>{failure=String(error)},4);
    const inputSubscription=terminal.onData(data=>input.enqueue('test',data));
    const scheduler=new helpers.TerminalOutputScheduler(terminal,{isVisible:()=>true,onFailure:error=>{failure=String(error)}});
    const screen=()=>Array.from({length:terminal.rows},(_,i)=>terminal.buffer.active.getLine(i)?.translateToString(true)).join('\\n');
    const marker=()=>{const m=screen().match(/SCROLL_MARKER_(\\d+)/);return m?Number(m[1]):undefined};
    ipcRenderer.on('test:event',(_e,msg)=>{
      if(msg.kind==='failure')failure=msg.reason;
      if(msg.kind!=='data')return;
      if(active){runtimeMax=Math.max(runtimeMax,msg.parseMs);runtimeSamples.push({at:msg.runtimeAt,sequence:msg.event.sequence,parseMs:msg.parseMs})}
      const received=performance.now();scheduler.write(msg.event.data,()=>{if(active)queueSamples.push(performance.now()-received);bytes+=msg.event.byteLength;ipcRenderer.send('test:output-ack',{sequence:msg.event.sequence,bytes})});
    });
    terminal.onRender(()=>{if(!active)return;const next=marker();if(next!==undefined && next!==lastMarker){const now=performance.now();samples.push({at:now-started,gap:now-previousAt,marker:next});if(latestInput){latencies.push(now-latestInput);latestInput=0}previousAt=now;lastMarker=next}});
    const sleep=ms=>new Promise(resolve=>setTimeout(resolve,ms));
    ipcRenderer.send('test:start');let accepted=false;const startup=performance.now();
    while(marker()===undefined){if(failure)throw Error(failure);if(performance.now()-startup>20000)throw Error('CLI startup did not show the synthetic conversation');if(!accepted&&screen().includes('Detected a custom API key')){accepted=true;input.enqueue('test','\\x1b[A\\r')}await sleep(100)}
    await sleep(300);const results=[];
    for(const fast of [false,true]){
      input.enqueue('test','\\x1b[1;5F');await input.waitForDrain();await sleep(500);await scheduler.flush();
      if(marker()<${Number(process.env.HEARTH_TEST_TURNS || 1200) * 30 - 50})throw Error('Failed to restore the bottom before a comparison');
      samples=[];latencies=[];runtimeSamples=[];queueSamples=[];runtimeMax=0;sentReports=0;started=previousAt=performance.now();lastMarker=marker();const initialMarker=lastMarker;active=true;
      const rect=terminal.element.querySelector('.xterm-screen').getBoundingClientRect();
      for(let i=0;i<120;i++){latestInput ||= performance.now();terminal.element.dispatchEvent(new WheelEvent('wheel',{bubbles:true,cancelable:true,clientX:rect.x+30,clientY:rect.y+30,deltaMode:0,deltaY:-rect.height/terminal.rows*(fast?80:2)}));await sleep(fast?4:16)}
      const ended=performance.now()-started;await sleep(500);await input.waitForDrain();await scheduler.flush();active=false;
      const p95=values=>[...values].sort((a,b)=>a-b)[Math.floor(values.length*.95)]??null;
      results.push({fast,sentReports,displacement:Math.abs(marker()-initialMarker),stepP95:p95(samples.map((s,i)=>Math.abs(s.marker-(i?samples[i-1].marker:initialMarker)))),changes:samples.length,firstChangeMs:samples[0]?.at,maxGapMs:Math.max(...samples.map(s=>s.gap)),tailMs:Math.max(0,(samples.at(-1)?.at??0)-ended),latencyP95:p95(latencies),rendererQueueP95:p95(queueSamples),runtimeMax,samples,runtimeSamples});
      if(failure)throw Error(failure);
    }
    inputSubscription.dispose();input.dispose();scheduler.dispose();return results;
  })()`);
    fs.writeFileSync(path.join(directory, 'results.json'), JSON.stringify(results, null, 2));
    console.log(JSON.stringify(results.map(({ samples, runtimeSamples, ...summary }) => summary)));
    fs.writeFileSync(
      path.join(directory, 'terminal.png'),
      (await win.webContents.capturePage()).toPNG(),
    );
    // Native reports must not turn physical distance into a burst of application commands.
    const valid = results.every(
      (x) =>
        x.sentReports > 0 &&
        x.sentReports <= 120 &&
        x.stepP95 <= 16 &&
        x.displacement <= 600 &&
        x.changes >= 10 &&
        x.maxGapMs < 150 &&
        x.tailMs < 100,
    );
    clearTimeout(watchdog);
    child.postMessage({ kind: 'stop' });
    app.exit(valid ? 0 : 1);
  })
  .catch((error) => {
    console.error(error);
    child?.kill();
    app.exit(1);
  });
