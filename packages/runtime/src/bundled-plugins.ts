import { existsSync, readFileSync } from 'node:fs';
import { isAbsolute, join, sep } from 'node:path';
import { pathToFileURL } from 'node:url';

// The legacy Runtime can read plugin assets when the source checkout is available.
const devRoot = process.env.HEARTH_DEV_BUNDLED_PLUGIN_ROOT;
const root =
  devRoot && isAbsolute(devRoot)
    ? pathToFileURL(join(devRoot, 'code-simplifier') + sep)
    : import.meta.url
      ? new URL('../../plugins/code-simplifier/', import.meta.url)
      : null;

export const bundledPluginFiles: Readonly<Record<string, string>> =
  root && existsSync(new URL('plugin.json', root))
    ? Object.fromEntries(
        [
          'plugin.json',
          'icon.png',
          'skills/code-simplifier/agents/openai.yaml',
          'skills/code-simplifier/SKILL.md',
        ].map((name) => [
          `code-simplifier/${name}`,
          name === 'icon.png'
            ? readFileSync(new URL(name, root)).toString('base64')
            : readFileSync(new URL(name, root), 'utf8').replace(/\r\n?/g, '\n'),
        ]),
      )
    : {};
