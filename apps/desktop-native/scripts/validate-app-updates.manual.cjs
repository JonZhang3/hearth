// Runs the real native host against a disposable signed loopback release.
// It does not publish a release, retain a signing key, or launch a window.
require('../../../scripts/require-window-tests.cjs')();
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const http = require('node:http');
const crypto = require('node:crypto');
const { spawnSync } = require('node:child_process');
if (process.platform !== 'darwin') throw new Error('This manual installation scenario requires macOS.');
const root = path.resolve(__dirname, '../../..');
const dataRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-update-parity-'));
fs.writeFileSync(path.join(dataRoot, 'preferences.json'), JSON.stringify({language:'zh-CN',theme:'system',notifications:{timing:'never',sound:'system',soundVolume:0}}));
const keys = crypto.generateKeyPairSync('ed25519');
const publicKey = keys.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64');
const current = require(path.join(root, 'apps/desktop/package.json')).version;
const parts = current.split('.').map(Number);
if (parts.length !== 3 || parts.some(value => !Number.isInteger(value))) throw new Error('A stable application version is required.');
parts[2]++;
const next = parts.join('.');
let manifest, archive, failedCheck=false, failedTransfer=false;
const server = http.createServer((request,response) => {
 if (request.url === '/manifest.json') {
  if (!failedCheck) { failedCheck=true; response.writeHead(503);response.end('Isolated check failure'); return; }
  response.setHeader('Content-Type','application/json');response.end(JSON.stringify(manifest));return;
 }
 if (request.url === '/archive.tar.gz') {
  if (!failedTransfer) {failedTransfer=true;response.writeHead(503);response.end('Isolated transfer failure');return;}
  response.setHeader('Content-Length',archive.length);
  let offset=0;
  const timer=setInterval(()=>{
   const end=Math.min(offset+65536,archive.length);
   response.write(archive.subarray(offset,end));offset=end;
   if(offset===archive.length){clearInterval(timer);response.end();}
  },10);
  response.on('close',()=>clearInterval(timer));return;
 }
 response.writeHead(404);response.end();
});
server.listen(0,'127.0.0.1',()=>{
 const feed=`http://127.0.0.1:${server.address().port}/manifest.json`;
 for(const [slot,version] of [['next',next],['current',current]]) {
  const build=spawnSync(process.execPath,[path.join(__dirname,'dev.cjs'),'--build-only','--update-validation','--data-root',dataRoot],{cwd:root,stdio:'inherit',env:{...process.env,HEARTH_VALIDATE_UPDATE_FEED:feed,HEARTH_VALIDATE_UPDATE_KEY:publicKey,HEARTH_VALIDATE_UPDATE_VERSION:version,HEARTH_VALIDATE_UPDATE_SLOT:slot}});
  if(build.status!==0){server.close();process.exit(build.status??1);}
 }
 const nextDirectory=path.join(root,'.native','update-validation-next');
 const archivePath=path.join(dataRoot,'archive.tar.gz');
 const packed=spawnSync('/usr/bin/tar',['-czf',archivePath,'-C',nextDirectory,'Hearth Native.app'],{stdio:'inherit',env:{...process.env,COPYFILE_DISABLE:'1'}});
 if(packed.status!==0){server.close();process.exit(packed.status??1);}
 archive=fs.readFileSync(archivePath);
 const digest=crypto.createHash('sha256').update(archive).digest();
 manifest={version:next,url:`http://127.0.0.1:${server.address().port}/archive.tar.gz`,size:archive.length,signature:crypto.sign(null,digest,keys.privateKey).toString('base64'),notes:'Disposable native installation parity scenario'};
 const result={dataRoot,currentVersion:current,nextVersion:next,bundle:path.join(root,'.native','update-validation-current','Hearth Native.app'),feed};
 fs.writeFileSync(path.join(dataRoot,'scenario.json'),JSON.stringify(result,null,2));
 console.log(JSON.stringify({ready:true,...result}));
});
for(const signal of ['SIGTERM','SIGINT']) process.on(signal,()=>server.close(()=>process.exit(0)));
