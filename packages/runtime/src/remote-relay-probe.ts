/** Runs with the host's existing Node and attaches without creating files or starting a daemon. */
export const REMOTE_RELAY_PROBE_SCRIPT = String.raw`
(() => {
const fs = require('node:fs');
const net = require('node:net');
const path = require('node:path');
const os = require('node:os');
const crypto = require('node:crypto');
const root = path.resolve(path.join(os.homedir(), '.hearth', 'remote'));
const hash = crypto.createHash('sha256').update(root).digest('hex');
const endpoint = process.platform === 'win32'
  ? '\\\\.\\pipe\\hearth-' + hash.slice(0, 32)
  : path.join(os.tmpdir(), 'hr-' + hash.slice(0, 16), 'relay.sock');
function frame(value) {
  const bytes = Buffer.from(JSON.stringify(value));
  const header = Buffer.alloc(4); header.writeUInt32BE(bytes.length);
  return Buffer.concat([header, bytes]);
}
if (process.platform !== 'win32') {
  try {
    const owner = fs.lstatSync(path.dirname(endpoint));
    if (owner.isDirectory() === false || owner.isSymbolicLink() || owner.uid !== process.getuid())
      throw new Error('Invalid socket directory owner');
  } catch (error) {
    process.stdout.write(frame({kind: 'relay.unavailable', reason: error.code === 'ENOENT' ? 'absent' : 'unresponsive'}));
    process.stdout.end(() => process.exit(0));
    return;
  }
}
let attached = false;
const socket = net.connect(endpoint);
socket.once('connect', () => {
  attached = true;
  try {
    const token = fs.readFileSync(path.join(root, 'relay.token'), 'utf8').trim();
    if (/^[0-9a-f]{64}$/.test(token) === false) throw new Error('Invalid token');
    socket.write(frame({kind: 'relay.attach', token}));
    process.stdin.pipe(socket); socket.pipe(process.stdout);
    process.stdin.once('end', () => socket.destroy());
  } catch {
    process.stdout.write(frame({kind: 'relay.unavailable', reason: 'unresponsive'}));
    socket.destroy();
  }
});
socket.once('error', error => {
  if (attached === false) process.stdout.write(frame({kind: 'relay.unavailable', reason:
    ['ENOENT', 'ECONNREFUSED'].includes(error.code) ? 'absent' : 'unresponsive'}));
  process.stdin.destroy();
});
socket.once('close', () => process.stdin.destroy());
})();
`;
