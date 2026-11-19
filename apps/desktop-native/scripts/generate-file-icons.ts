// Build-time extraction preserves the original resolver tables and licensed SVGs.
import { readFileSync, writeFileSync, mkdirSync, copyFileSync } from 'node:fs';
import path from 'node:path';
const root = path.resolve(import.meta.dir, '../../..');
const sourcePath = path.join(root, 'apps/desktop/src/renderer/components/file-type-icon.tsx');
const source = readFileSync(sourcePath, 'utf8');
const destination = path.join(root, 'apps/desktop-native/internal/fileicons');
mkdirSync(path.join(destination, 'svg'), {recursive:true});
let declarations = '';
for (const match of source.matchAll(/import (\w+) from '([^']+\.svg)\?raw';/g)) {
 const [,name,resource] = match;
 const resolved = resource.startsWith('@') ? path.join(root,'apps/desktop/node_modules',resource) : path.resolve(path.dirname(sourcePath),resource);
 copyFileSync(resolved,path.join(destination,'svg',name+'.svg'));
 declarations += `const ${name} = ${JSON.stringify(name)};\n`;
}
const tables = source.slice(source.indexOf('const ICON_SOURCES ='), source.indexOf('/** Resolves exact filenames'));
const js = new Bun.Transpiler({loader:'ts'}).transformSync(declarations+tables+'\nreturn {sources:ICON_SOURCES,colors:COLORS,names:FILE_NAMES,prefixes:FILE_NAME_PREFIXES,extensions:EXTENSIONS};');
writeFileSync(path.join(destination,'catalog.json'),JSON.stringify(new Function(js)(),null,2)+'\n');
copyFileSync(path.join(root,'apps/desktop/src/renderer/assets/file-icons/README.md'),path.join(destination,'svg','README.md'));
copyFileSync(path.join(root,'apps/desktop/node_modules/@pierre/vscode-icons/LICENSE.md'),path.join(destination,'svg','PIERRE-LICENSE'));
