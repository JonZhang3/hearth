import { expect, test } from 'bun:test';
import { PiJsonlDecoder, PiRpcClient } from './pi-rpc.ts';

test('Pi JSONL preserves fragmented Unicode, CRLF and multiple frames', () => {
  const decoder = new PiJsonlDecoder();
  const bytes = Buffer.from('{"text":"中文😀"}\r\n{"id":"second"}\n');
  const values = [...bytes].flatMap((byte) => decoder.push(Buffer.from([byte])));
  expect(values).toEqual([{ text: '中文😀' }, { id: 'second' }]);
  expect(() => decoder.push(Buffer.from('oops\n'))).toThrow();
});

const fixture = `
const readline = require('node:readline');
let first;
readline.createInterface({input:process.stdin}).on('line', line => {
 const request=JSON.parse(line);
 const send = value => process.stdout.write(JSON.stringify(value)+'\\n');
 const response = data => send({type:'response',id:request.id,success:true,data});
 if(request.type==='first') first=request;
 else if(request.type==='second') { response('second'); send({type:'response',id:first.id,success:true,data:'first'}); }
 else if(request.type==='prompt') { send({type:'agent_settled'}); response({disposition:'started'}); }
 else if(request.type==='queue') response({disposition:'queued'});
 else if(request.type==='handled') response({disposition:'handled'});
 else if(request.type==='crash') process.exit(7);
});
`;
function client() {
  return new PiRpcClient(process.execPath, ['-e', fixture], { env: process.env });
}
test('Pi correlates out of order responses and keeps fast settlement independent of prompt acknowledgement', async () => {
  const rpc = client();
  const events: string[] = [];
  rpc.subscribe((event) => events.push(event.type));
  try {
    expect(await Promise.all([rpc.request('first'), rpc.request('second')])).toEqual([
      'first',
      'second',
    ]);
    expect(await rpc.request('prompt')).toEqual({ disposition: 'started' });
    expect(events).toEqual(['agent_settled']);
    expect(await rpc.request('queue')).toEqual({ disposition: 'queued' });
    expect(await rpc.request('handled')).toEqual({ disposition: 'handled' });
  } finally {
    await rpc.dispose();
  }
});
test('Pi cancellation, timeout and crash reject pending requests and remove listeners', async () => {
  const rpc = client();
  const controller = new AbortController();
  try {
    const cancelled = rpc.request('wait', {}, { signal: controller.signal });
    controller.abort();
    await expect(cancelled).rejects.toThrow('cancelled');
    await expect(rpc.request('wait', {}, { timeout: 10 })).rejects.toThrow('timed out');
    const pending = rpc.request('wait');
    const crashed = rpc.request('crash');
    const results = await Promise.allSettled([pending, crashed]);
    expect(results.every((result) => result.status === 'rejected')).toBe(true);
    expect((rpc as any).pending.size).toBe(0);
  } finally {
    await rpc.dispose();
  }
});

test('Pi does not write a cancelled request after backpressure clears', async () => {
  const rpc = client();
  let release!: () => void;
  (rpc as any).writes = new Promise<void>((resolve) => {
    release = resolve;
  });
  const controller = new AbortController();
  const cancelled = rpc.request('crash', {}, { signal: controller.signal });
  controller.abort();
  await expect(cancelled).rejects.toThrow('cancelled');
  release();
  try {
    expect(await rpc.request('handled')).toEqual({ disposition: 'handled' });
    expect((rpc as any).pending.size).toBe(0);
    expect((rpc as any).queuedBytes).toBe(0);
  } finally {
    await rpc.dispose();
  }
});

test('Pi retains startup events until the first subscriber attaches', async () => {
  const rpc = new PiRpcClient(
    process.execPath,
    [
      '-e',
      `
    process.stdout.write(JSON.stringify({type:'extension_ui_request',method:'notify',message:'startup'})+'\\n');
    ${fixture}
  `,
    ],
    { env: process.env },
  );
  try {
    await rpc.request('handled');
    const events: any[] = [];
    rpc.subscribe((event) => events.push(event));
    expect(events.map((event) => event.message)).toEqual(['startup']);
    const later: any[] = [];
    rpc.subscribe((event) => later.push(event));
    expect(later).toEqual([]);
  } finally {
    await rpc.dispose();
  }
});

test('Pi carries supported multi-image payloads larger than 32 MiB', async () => {
  const rpc = new PiRpcClient(
    process.execPath,
    [
      '-e',
      `
    require('node:readline').createInterface({input:process.stdin}).on('line', line => {
      const request=JSON.parse(line);
      process.stdout.write(JSON.stringify({type:'response',id:request.id,data:request.images})+'\\n');
    });
  `,
    ],
    { env: process.env },
  );
  try {
    const images = Array.from({ length: 3 }, () => ({ data: 'a'.repeat(12 * 1024 * 1024) }));
    const result = await rpc.request('prompt', { images });
    expect(result.map((image: any) => image.data.length)).toEqual(
      images.map((image) => image.data.length),
    );
  } finally {
    await rpc.dispose();
  }
});
