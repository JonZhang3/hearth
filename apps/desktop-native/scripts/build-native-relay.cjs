// Build-time only: ship host binaries so deployment never needs a remote SDK.
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const crypto = require('node:crypto');
const { spawnSync } = require('node:child_process');
const root = path.resolve(__dirname, '../../..');
function files(directory) {
 return fs.readdirSync(directory,{withFileTypes:true}).flatMap(entry=>entry.isDirectory()?files(path.join(directory,entry.name)):[path.join(directory,entry.name)]).sort();
}
const hash=crypto.createHash('sha256');
for(const file of [...files(path.join(root,'internal')),...files(path.join(__dirname,'../internal/runtime')),...files(path.join(root,'apps/desktop-native/cmd/hearth-relay')),path.join(root,'go.mod'),path.join(root,'go.sum'),__filename]){
 if(file.endsWith('_test.go'))continue;
 hash.update(path.relative(root,file));hash.update(fs.readFileSync(file));
}
const buildId=hash.digest('hex');
const out=(process.argv[2] && !process.argv[2].startsWith('--') ? process.argv[2] : undefined) || path.join(os.tmpdir(),'hearth-native-relay-assets',buildId);
fs.mkdirSync(out,{recursive:true});
const targets=process.argv.includes('--all')?['darwin-arm64','darwin-amd64','linux-arm64','linux-amd64','windows-arm64','windows-amd64']:[`${process.platform==='win32'?'windows':process.platform}-${process.arch==='x64'?'amd64':process.arch}`];
let existing={};try{existing=JSON.parse(fs.readFileSync(path.join(out,'manifest.json'),'utf8'));}catch{}
const artifacts=existing.buildId===buildId?existing.artifacts:[];
for(const target of targets){
 const [platform,arch]=target.split('-');
 const file=`hearth-relay-${target}${platform==='windows'?'.exe':''}`;
 const destination=path.join(out,file);
 let current=artifacts.find(artifact=>artifact.file===file);
 if(!current||!fs.existsSync(destination)||crypto.createHash('sha256').update(fs.readFileSync(destination)).digest('hex')!==current.sha256){
  const result=spawnSync('go',['build','-trimpath','-ldflags',`-s -w -X main.buildID=${buildId}`,'-o',destination,'./apps/desktop-native/cmd/hearth-relay'],{cwd:root,env:{...process.env,CGO_ENABLED:'0',GOOS:platform,GOARCH:arch},stdio:'inherit'});
  if(result.status!==0)process.exit(result.status??1);
  const bytes=fs.readFileSync(destination);
  current={platform:platform==='windows'?'win32':platform,arch:arch==='amd64'?'x64':arch,file,sha256:crypto.createHash('sha256').update(bytes).digest('hex'),size:bytes.length};
  const index=artifacts.findIndex(artifact=>artifact.file===file);if(index>=0)artifacts[index]=current;else artifacts.push(current);
 }
}
fs.writeFileSync(path.join(out,'manifest.json'),JSON.stringify({buildId,artifacts},null,2)+'\n');
console.log(out);
