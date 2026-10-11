const { app, BrowserWindow, session } = require('electron');
const { createServer } = require('node:http');
const { connect } = require('node:net');
const { mkdtempSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const assert = require('node:assert/strict');
const { SshBrowserProxy } = require('../.vite/ssh-test/proxy.cjs');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-ssh-browser-'));
app.setPath('userData', directory);
let window, proxy, local, remote;
const destinations = [];
let available = true;
let localHits = 0;
const timeout = setTimeout(() => finish(new Error('SSH Browser verification timed out.')), 30000);
const listen = (server) => new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
async function finish(error) {
  clearTimeout(timeout);
  window?.destroy();
  proxy?.close();
  local?.close();
  remote?.close();
  if (error) console.error(error);
  else
    console.log(
      'SSH_BROWSER_NETWORK: PASS remote localhost, remote DNS, disconnect without local fallback',
    );
  rmSync(directory, { recursive: true, force: true });
  app.exit(error ? 1 : 0);
}
app
  .whenReady()
  .then(async () => {
    local = createServer((_request, response) => {
      localHits++;
      response.end('LOCAL');
    });
    remote = createServer((_request, response) => {
      response.end('<html><body>REMOTE</body></html>');
    });
    await listen(local);
    await listen(remote);
    proxy = new SshBrowserProxy({
      connect: async () => undefined,
      requireTransport() {
        if (!available) throw new Error('SSH disconnected.');
        return {
          onClose: () => () => undefined,
          async forward(host, port) {
            destinations.push({ host, port });
            return connect(remote.address().port, '127.0.0.1');
          },
        };
      },
    });
    const proxyPort = await proxy.prepare('host');
    const guestSession = session.fromPartition('hearth-browser-private-network-ssh-host');
    await guestSession.setProxy({
      mode: 'fixed_servers',
      proxyRules: `socks5://127.0.0.1:${proxyPort}`,
      proxyBypassRules: '<-loopback>',
    });
    window = new BrowserWindow({
      show: false,
      webPreferences: { session: guestSession, contextIsolation: true, nodeIntegration: false },
    });
    const localPort = local.address().port;
    for (const host of ['127.0.0.1', 'ssh-only.invalid']) {
      await window.loadURL(`http://${host}:${localPort}/`);
      assert.equal(
        await window.webContents.executeJavaScript('document.body.textContent'),
        'REMOTE',
      );
      assert.ok(
        destinations.some(
          (destination) => destination.host === host && destination.port === localPort,
        ),
      );
    }
    available = false;
    await guestSession.closeAllConnections();
    await assert.rejects(window.loadURL(`http://127.0.0.1:${localPort}/disconnected`));
    assert.equal(localHits, 0);
    await finish();
  })
  .catch(finish);
