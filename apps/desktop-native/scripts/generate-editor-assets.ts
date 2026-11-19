import { COLOR_THEMES, loadSyntaxTheme } from '../../../packages/ui/src/lib/color-themes';

const source = await Bun.file(new URL('../../desktop/src/renderer/features/files/language.ts', import.meta.url)).text();
const languages: Record<string, Record<string, string>> = {};
for (const name of ['EXTENSIONS', 'FILENAMES', 'LANGUAGE_ALIASES', 'LANGUAGE_LOADERS']) {
  const body = source.match(new RegExp('const ' + name + '[^=]*= \\{([\\s\\S]*?)\\n\\}'))?.[1];
  if (!body) throw new Error('Missing language catalog ' + name);
  languages[name] = Object.fromEntries(
    [...body.matchAll(/^\s*(?:'([^']+)'|([\w-]+)):\s*(?:'([^']+)'|\(\) => import\()/gm)]
      .map(([, quoted, bare, language]) => [quoted ?? bare, language ?? quoted ?? bare]),
  );
}
const scopes = {
  keyword: ['keyword.control', 'keyword', 'storage.type'],
  type: ['entity.name.type', 'support.type', 'entity.name.class'],
  function: ['entity.name.function', 'support.function'],
  variable: ['variable.other.readwrite', 'variable', 'variable.other'],
  property: ['variable.other.property', 'support.type.property-name', 'meta.object-literal.key'],
  constant: ['constant.language', 'constant.other', 'variable.other.constant'],
  number: ['constant.numeric'],
  string: ['string.quoted', 'string'],
  escape: ['constant.character.escape'],
  regexp: ['string.regexp'],
  comment: ['comment.line', 'comment'],
  operator: ['keyword.operator', 'keyword'],
  punctuation: ['punctuation'],
  tag: ['entity.name.tag'],
  attribute: ['entity.other.attribute-name'],
  meta: ['meta.preprocessor', 'storage.modifier'],
  heading: ['markup.heading'],
  emphasis: ['markup.italic'],
  strong: ['markup.bold'],
  link: ['markup.underline.link', 'string.other.link'],
  code: ['markup.inline.raw', 'markup.raw'],
  inserted: ['markup.inserted'],
  deleted: ['markup.deleted'],
  invalid: ['invalid.illegal', 'invalid'],
};
const themes = Object.fromEntries(await Promise.all(
  [...new Set(COLOR_THEMES.flatMap((theme) => [theme.light.syntax, theme.dark.syntax]))].map(async (name) => {
    const theme = (await loadSyntaxTheme(name)).default;
    const foreground = theme.colors?.['editor.foreground'] ?? theme.fg;
    const entries = Object.entries(scopes).map(([token, candidates]) => {
      let color: string | undefined;
      let style: string | undefined;
      for (const candidate of candidates) {
        let specificity = -1;
        for (const { scope, settings } of theme.tokenColors ?? []) {
          const selectors = Array.isArray(scope) ? scope : (scope ?? '').split(',');
          for (const selector of selectors) {
            const key = selector.trim();
            if (!key || (candidate !== key && !candidate.startsWith(key + '.'))) continue;
            if (key.length < specificity) continue;
            specificity = key.length;
            color = settings.foreground;
            style = settings.fontStyle;
          }
        }
        if (specificity >= 0) break;
      }
      return [token, { color: color?.toLowerCase() === foreground?.toLowerCase() ? undefined : color,
        bold: style?.includes('bold') || undefined, italic: style?.includes('italic') || undefined }];
    });
    return [name, Object.fromEntries(entries)];
  }),
));
await Bun.write(new URL('../internal/editorappearance/catalog.json', import.meta.url),
  JSON.stringify({ languages, themes }, null, 2) + '\n');
