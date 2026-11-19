// Keep the native parser on the same grammar and plugin versions as ChatMarkdown.
import { unified } from '../../desktop/node_modules/unified/index.js';
import remarkParse from '../../desktop/node_modules/remark-parse/index.js';
import remarkGfm from '../../desktop/node_modules/remark-gfm/index.js';
import remarkMath from '../../desktop/node_modules/remark-math/index.js';
import remarkBreaks from '../../desktop/node_modules/remark-breaks/index.js';
const parser = unified().use(remarkParse).use(remarkGfm).use(remarkMath).use(remarkBreaks);
(globalThis as any).hearthParseMarkdown = (text: string) => {
 const tree = parser.runSync(parser.parse(text));
 const preserve = (node: any) => {
  if (['math', 'inlineMath', 'html', 'image'].includes(node.type) && node.position) {
   node.raw = text.slice(node.position.start.offset, node.position.end.offset);
  }
  node.children?.forEach(preserve);
 };
 preserve(tree);
 return JSON.stringify(tree);
};
