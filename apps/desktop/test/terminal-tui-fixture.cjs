// Isolated CLI session for the opt-in full Terminal tab regression.
const fs = require('node:fs');
const path = require('node:path');
const http = require('node:http');
const crypto = require('node:crypto');
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

exports.createTerminalTuiFixture = async function ({ root, directory, window, session }) {
  const entry = path.join(directory, 'terminal-runtime.ts');
  fs.writeFileSync(
    entry,
    ['headless-terminal-model', 'terminal-output-flow', 'terminal-operation-queue']
      .map(
        (name) => `export * from ${JSON.stringify(path.join(root, 'packages/runtime/src', name))};`,
      )
      .join('\n'),
  );
  const bundle = path.join(directory, 'terminal-runtime.cjs');
  execFileSync('bun', ['build', entry, '--target=node', '--format=cjs', '--outfile', bundle]);
  const { HeadlessTerminalModel, TerminalOutputFlow, TerminalOperationQueue } = require(bundle);
  const pty = require(path.join(root, 'packages/runtime/node_modules/node-pty'));
  const config = path.join(directory, 'cli');
  const workspace = path.join(directory, 'workspace');
  fs.mkdirSync(config);
  fs.mkdirSync(workspace);
  const id = crypto.randomUUID();
  const project = path.join(
    config,
    'projects',
    fs.realpathSync(workspace).replace(/[^a-zA-Z0-9]/g, '-'),
  );
  fs.mkdirSync(project, { recursive: true });
  const records = [];
  let parent = null;
  for (const role of ['user', 'assistant']) {
    const uuid = crypto.randomUUID();
    records.push({
      parentUuid: parent,
      isSidechain: false,
      userType: 'external',
      cwd: workspace,
      sessionId: id,
      version: '2.1.310',
      gitBranch: '',
      type: role,
      uuid,
      timestamp: new Date().toISOString(),
      message:
        role === 'user'
          ? { role, content: 'Show diagnostic output' }
          : {
              id: 'msg_' + uuid,
              type: 'message',
              role,
              model: 'claude-sonnet-4-6',
              content: [
                {
                  type: 'text',
                  text: 'TERMINAL_READY\n' + 'Initial diagnostic content.\n'.repeat(30),
                },
              ],
              stop_reason: 'end_turn',
              stop_sequence: null,
              usage: { input_tokens: 1, output_tokens: 1 },
            },
    });
    parent = uuid;
  }
  fs.writeFileSync(
    path.join(project, id + '.jsonl'),
    records.map((record) => JSON.stringify(record)).join('\n') + '\n',
  );
  fs.writeFileSync(
    path.join(config, '.claude.json'),
    JSON.stringify({
      hasCompletedOnboarding: true,
      theme: 'dark',
      projects: { [fs.realpathSync(workspace)]: { hasTrustDialogAccepted: true } },
    }),
  );
  let completed = false,
    started = false,
    stopped = false,
    child,
    failure;
  const server = http.createServer(async (request, response) => {
    const chunks = [];
    for await (const chunk of request) chunks.push(chunk);
    if (request.url.includes('count_tokens')) {
      response.end('{"input_tokens":10}');
      return;
    }
    started = true;
    response.writeHead(200, { 'Content-Type': 'text/event-stream' });
    const emit = (type, fields = {}) =>
      response.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...fields })}\n\n`);
    emit('message_start', {
      message: {
        id: 'msg_stream',
        type: 'message',
        role: 'assistant',
        model: 'claude-sonnet-4-6',
        content: [],
        stop_reason: null,
        stop_sequence: null,
        usage: { input_tokens: 10, output_tokens: 0 },
      },
    });
    emit('content_block_start', { index: 0, content_block: { type: 'text', text: '' } });
    for (let line = 0; line < 600 && !stopped && !response.destroyed; line += 5) {
      emit('content_block_delta', {
        index: 0,
        delta: {
          type: 'text_delta',
          text: Array.from(
            { length: 5 },
            (_, offset) => `LINE_${String(line + offset).padStart(4, '0')} diagnostic output\n`,
          ).join(''),
        },
      });
      await wait(60);
    }
    emit('content_block_stop', { index: 0 });
    emit('message_delta', {
      delta: { stop_reason: 'end_turn', stop_sequence: null },
      usage: { output_tokens: 3000 },
    });
    emit('message_stop');
    response.end();
    completed = true;
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const queue = new TerminalOperationQueue();
  const model = new HeadlessTerminalModel(session.cols, session.rows, {
    kittyKeyboard: true,
    respond: (data) => {
      if (!stopped) child?.write(data);
    },
  });
  const flow = new TerminalOutputFlow({
    sessionId: session.id,
    publishData: (event) => window.webContents.send('hearth:terminal:event', event),
    requireSnapshot: (event) => window.webContents.send('hearth:terminal:event', event),
    pauseProducer: () => child?.pause(),
    resumeProducer: () => child?.resume(),
  });
  let cols = session.cols,
    rows = session.rows;
  const fixture = {
    copies: [],
    inputs: [],
    ready() {
      if (child) return;
      child = pty.spawn(
        process.env.HEARTH_TEST_CLAUDE ||
          path.join(require('node:os').homedir(), '.local/bin/claude'),
        ['--bare', '--resume', id, '--settings', '{"disableAllHooks":true}', '--strict-mcp-config'],
        {
          cwd: workspace,
          cols,
          rows,
          env: {
            PATH: process.env.PATH,
            HOME: require('node:os').homedir(),
            LANG: 'en_US.UTF-8',
            TERM: 'xterm-256color',
            COLORTERM: 'truecolor',
            CLAUDE_CONFIG_DIR: config,
            ANTHROPIC_API_KEY: 'test-local-no-api',
            ANTHROPIC_BASE_URL: `http://127.0.0.1:${server.address().port}`,
            CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC: '1',
            DISABLE_AUTOUPDATER: '1',
            CLAUDE_CODE_NO_FLICKER: '1',
          },
        },
      );
      child.onData((data) => {
        const bytes = flow.reserve(data);
        queue.enqueueOutput(data, bytes, async (text, reserved) => {
          try {
            await model.write(text, { respond: true });
            if (!stopped) flow.commit(text, reserved);
          } catch (error) {
            failure = error;
          }
        });
      });
    },
    write: (data) => {
      fixture.inputs.push(data);
      child?.write(data);
    },
    resize: (size) =>
      queue.run(() => {
        cols = size.cols;
        rows = size.rows;
        model.resize(cols, rows);
        child?.resize(cols, rows);
      }),
    acknowledge: (input) => flow.acknowledge(input.throughSequence, input.processedBytes),
    visibility: (input) => flow.setVisibility(input.visible),
    snapshot: () =>
      queue.run(async () => ({
        sessionId: session.id,
        ansi: await model.serialize(),
        cols,
        rows,
        throughSequence: flow.latestSequence,
        screen: model.screen,
        keyboardFlags: model.keyboardMode.currentFlags,
        createdAt: new Date().toISOString(),
      })),
    async verify() {
      const run = (code) => window.webContents.executeJavaScript(code);
      await run(
        `window.tui = [...window.fixture.instances][0]; window.tuiText = () => Array.from({length:tui.rows},(_,i)=>tui.buffer.active.getLine(tui.buffer.active.viewportY+i)?.translateToString(true)).join('\\n'); null`,
      );
      async function until(check, label, timeout = 25000) {
        const start = Date.now();
        while (!(await check())) {
          if (failure) throw failure;
          if (Date.now() - start > timeout)
            throw Error(
              label +
                ': ' +
                JSON.stringify(fixture.inputs.slice(-20)) +
                '\n' +
                (await run('tuiText()')),
            );
          await wait(50);
        }
      }
      await until(async () => {
        const text = await run('tuiText()');
        if (text.includes('Detected a custom API')) child.write('\x1b[A\r');
        return text.includes('Initial diagnostic');
      }, 'CLI startup');
      child.write('Produce output\r');
      await until(() => started, 'mock request');
      await until(
        async () => /LINE_0[1-9]/.test(await run('tuiText()')),
        'stream exceeds viewport',
      );
      const results = [];
      async function interact(label) {
        const point = await run(
          `(() => {const r=tui.screenElement.getBoundingClientRect();return {x:Math.round(r.x+10),y:Math.round(r.y+80),right:Math.round(r.x+Math.min(160,r.width-10))}})()`,
        );
        const before = await run('tuiText()');
        const inputCount = fixture.inputs.length;
        for (let i = 0; i < 8; i++) {
          window.webContents.sendInputEvent({
            type: 'mouseWheel',
            x: point.x,
            y: point.y,
            deltaY: 80,
            deltaX: 0,
          });
          await wait(40);
        }
        await wait(150);
        const after = await run('tuiText()');
        assert.notEqual(
          after,
          before,
          label +
            ' scroll changes visible content ' +
            JSON.stringify({
              inputs: fixture.inputs.slice(inputCount),
              state: await run(
                '({modes:tui.modes,visible:tui.element.checkVisibility(),hit:document.elementFromPoint(' +
                  point.x +
                  ',' +
                  point.y +
                  ')?.className})',
              ),
            }),
        );
        const copies = fixture.copies.length;
        window.webContents.sendInputEvent({
          type: 'mouseDown',
          x: point.x,
          y: point.y,
          button: 'left',
          clickCount: 1,
        });
        await wait(50);
        window.webContents.sendInputEvent({
          type: 'mouseMove',
          x: point.right,
          y: point.y,
          modifiers: ['leftButtonDown'],
        });
        await wait(50);
        window.webContents.sendInputEvent({
          type: 'mouseUp',
          x: point.right,
          y: point.y,
          button: 'left',
          clickCount: 1,
        });
        await until(() => fixture.copies.length > copies, label + ' app selection copy', 5000);
        assert.ok(fixture.copies.at(-1).trim(), 'selected text is nonempty');
        results.push({ label, copied: fixture.copies.at(-1), before, after });
      }
      await interact('streaming');
      await until(() => completed, 'stream completion');
      await wait(400);
      await interact('finished');
      await run(
        `window.fixture.store.setState(state=>({workspaceSession:{...state.workspaceSession,activeTabId:'chat',tabGroups:state.workspaceSession.tabGroups.map(g=>({...g,activeTabId:'chat'}))}}))`,
      );
      await wait(200);
      await run(
        `window.fixture.store.setState(state=>({workspaceSession:{...state.workspaceSession,activeTabId:'terminal',tabGroups:state.workspaceSession.tabGroups.map(g=>({...g,activeTabId:'terminal'}))}}))`,
      );
      await wait(500);
      await interact('tab-return');
      await run('tui.selectAll();tui.clearSelection()');
      await interact('selection-control');
      fs.writeFileSync(path.join(directory, 'terminal-tui.json'), JSON.stringify(results, null, 2));
      fs.writeFileSync(
        path.join(directory, 'terminal-tui.png'),
        (await window.webContents.capturePage()).toPNG(),
      );
      console.log(
        'Terminal TUI regression: 4 scroll/selection scenarios passed. Artifacts:',
        directory,
      );
    },
    dispose() {
      if (stopped) return;
      stopped = true;
      child?.kill();
      server.closeAllConnections();
      server.close();
      model.dispose();
    },
  };
  return fixture;
};
