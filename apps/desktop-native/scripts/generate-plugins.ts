import { readFileSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { bundledPluginFiles } from '../../../packages/runtime/src/bundled-plugins';

// Import the original explicit bundle selection, preserving resource order and
// bytes. Bun is build tooling only; the Go executable embeds this archive.
const target = fileURLToPath(
  new URL('../internal/runtime/resources/plugins.generated.json', import.meta.url),
);
const content =
  JSON.stringify(Object.entries(bundledPluginFiles).map(([Path, Content]) => ({ Path, Content }))) +
  '\n';
if (process.argv.includes('--check')) {
  if (readFileSync(target, 'utf8') !== content) {
    throw new Error('Native plugin archive is stale. Run go generate ./apps/desktop-native/internal/runtime.');
  }
} else {
  writeFileSync(target, content);
}
