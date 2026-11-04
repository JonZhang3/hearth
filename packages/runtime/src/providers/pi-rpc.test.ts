import { expect, test } from 'bun:test';
import { PiRpcClient } from './pi-rpc.ts';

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
