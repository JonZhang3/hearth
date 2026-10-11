const { app, utilityProcess } = require('electron');
const path = require('node:path');
const { mkdtempSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-askpass-app-'));
app.setPath('userData', directory);
let child;
const timer = setTimeout(() => finish(new Error('SSH askpass verification timed out.')), 15000);
function finish(error) {
  clearTimeout(timer);
  child?.kill();
  rmSync(directory, { recursive: true, force: true });
  if (error) console.error(error);
  else console.log('SSH_ASKPASS_ELECTRON: PASS');
  app.exit(error ? 1 : 0);
}
app
  .whenReady()
  .then(() => {
    child = utilityProcess.fork(path.resolve(process.argv[2]), [], { stdio: 'pipe' });
    child.stdout.on('data', (bytes) => process.stdout.write(bytes));
    child.stderr.on('data', (bytes) => process.stderr.write(bytes));
    child.once('message', (message) => finish(message.ok ? undefined : new Error(message.message)));
  })
  .catch(finish);
