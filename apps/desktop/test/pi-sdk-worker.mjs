import { createServer } from 'node:http';
import { readFile, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';

const root = process.env.HEARTH_PI_SDK_ROOT;
const home = process.env.HOME;
process.env.PI_CODING_AGENT_DIR = home;
let runtime;
let calls = 0;
const server = createServer(async (request, response) => {
  if (request.method !== 'POST') {
    response.writeHead(405).end();
    return;
  }
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  const rpc = JSON.parse(Buffer.concat(chunks).toString());
  if (rpc.id === undefined) {
    response.writeHead(202).end();
    return;
  }
  let result = {};
  if (rpc.method === 'initialize')
    result = {
      protocolVersion: '2025-03-26',
      capabilities: { tools: {} },
      serverInfo: { name: 'packaged-test', version: '1' },
    };
  if (rpc.method === 'tools/list')
    result = {
      tools: [
        { name: 'echo', description: 'Echo', inputSchema: { type: 'object', properties: {} } },
      ],
    };
  if (rpc.method === 'tools/call') {
    calls++;
    result = { content: [{ type: 'text', text: 'PACKAGED_MCP_OK' }] };
  }
  response
    .writeHead(200, { 'content-type': 'application/json' })
    .end(JSON.stringify({ jsonrpc: '2.0', id: rpc.id, result }));
});
try {
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const sdk = await import(
    pathToFileURL(join(root, 'node_modules/@earendil-works/pi-coding-agent/dist/index.js')).href
  );
  const ai = await import(
    pathToFileURL(join(root, 'node_modules/@earendil-works/pi-ai/dist/index.js')).href
  );
  const version = JSON.parse(
    await readFile(join(root, 'node_modules/@earendil-works/pi-coding-agent/package.json'), 'utf8'),
  ).version;
  if (version !== '1.2.0') throw new Error('Wrong packaged Pi SDK version');
  await writeFile(
    join(home, 'mcp.json'),
    JSON.stringify({
      mcpServers: {
        test: {
          url: `http://127.0.0.1:${server.address().port}/mcp`,
          headers: { Authorization: 'Bearer test' },
        },
      },
    }),
  );
  const faux = ai.fauxProvider({ provider: 'packaged-test', models: [{ id: 'test' }] });
  faux.setResponses([
    ai.fauxAssistantMessage(
      ai.fauxToolCall('codemode', { code: 'text(await tools.mcp__test__echo({}));' }),
      { stopReason: 'toolUse' },
    ),
    ai.fauxAssistantMessage('done'),
  ]);
  const services = await sdk.createAgentSessionServices({
    cwd: home,
    agentDir: home,
    resourceLoaderOptions: {
      extensionFactories: [
        sdk.createCodemodeExtension(),
        sdk.createToolSearchExtension(),
        sdk.createMcpExtension(),
        (pi) => pi.registerProvider(faux.provider),
      ],
    },
  });
  runtime = await sdk.createAgentSessionFromServices({
    services,
    sessionManager: sdk.SessionManager.inMemory(home),
    model: faux.getModel(),
  });
  await runtime.session.bindExtensions({});
  await runtime.session.prompt('Call the MCP echo tool');
  if (calls !== 1 || !JSON.stringify(runtime.session.messages).includes('PACKAGED_MCP_OK'))
    throw new Error('Packaged MCP / codemode invocation failed');
  process.parentPort.postMessage({ ok: true, version });
} catch (error) {
  process.parentPort.postMessage({ ok: false, error: error.stack });
} finally {
  await runtime?.session.dispose();
  await new Promise((resolve) => server.close(resolve));
}
