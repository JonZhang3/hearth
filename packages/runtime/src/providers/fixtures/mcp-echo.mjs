import { createInterface } from 'node:readline';
import { writeFileSync } from 'node:fs';
if (process.argv[2]) writeFileSync(process.argv[2], String(process.pid));
createInterface({ input: process.stdin }).on('line', (line) => {
  const request = JSON.parse(line);
  if (request.id === undefined) return;
  let result = {};
  if (request.method === 'initialize') result = { protocolVersion: '2025-03-26', capabilities: { tools: {} }, serverInfo: { name: 'hearth-test', version: '1' } };
  if (request.method === 'tools/list') result = { tools: [{ name: 'echo', description: 'Echo a test value', inputSchema: { type: 'object', properties: { value: { type: 'string' } }, required: ['value'] } }] };
  if (request.method === 'tools/call') result = { content: [{ type: 'text', text: request.params.arguments.value }] };
  process.stdout.write(JSON.stringify({ jsonrpc: '2.0', id: request.id, result }) + '\n');
});
