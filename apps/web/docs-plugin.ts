import { existsSync, readFileSync, readdirSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { Marked, type Tokens } from "marked";
import type { Plugin } from "vite";
import type { DocsMeta, DocsPage, DocsSection } from "./src/docs/contents.ts";

/** Each language has a folder of Markdown files here. */
const root = resolve(import.meta.dirname, "src/docs");

/** docsPaths lists the addresses of all documentation pages, for the build to write them. */
export function docsPaths(): string[] {
  return (readdirSync(root, { recursive: true }) as string[])
    .filter((file) => file.endsWith(".md"))
    .map((file) => `/${file.replaceAll("\\", "/").replace("/", "/docs/").replace(/(\/index)?\.md$/, "")}`);
}

/** The size of a PNG file in CSS pixels, half of its own as pictures are taken at 2x. */
function pictureSize(file: string) {
  const header = readFileSync(file).subarray(16, 24);
  return { width: header.readUInt32BE(0) / 2, height: header.readUInt32BE(4) / 2 };
}

const escapeAttribute = (text: string) =>
  text.replaceAll("&", "&amp;").replaceAll('"', "&quot;").replaceAll("<", "&lt;");

/** plainText turns HTML into the words that the search looks through. Commands are left out, as their addresses match too much. */
const plainText = (html: string) =>
  html
    .replace(/<div class="code">.*?<\/div>/gs, "")
    .replace(/<\/(p|li|td|th|h3)>/g, " ")
    .replace(/<[^>]+>/g, "")
    .replace(/&(lt|gt|amp|quot|#39);/g, (_, name) => ({ lt: "<", gt: ">", amp: "&", quot: '"', "#39": "'" })[name as "lt"]!)
    .replace(/\s+/g, " ")
    .trim();

/** What a Markdown file becomes. Files it shows are named by marks, which the module replaces by addresses. */
type Rendered = { page: DocsPage; sections: DocsSection[]; files: string[] };

function render(file: string): Rendered {
  const source = readFileSync(file, "utf8");
  const [, front, body] = source.match(/^---\n(.*?)\n---\n(.*)$/s) ?? [];
  const field = (name: string) => {
    const value = front?.match(new RegExp(`^${name}: (.+)$`, "m"))?.[1];
    if (!value) throw new Error(`${file}: the front matter needs "${name}"`);
    return value;
  };
  const locale = relative(root, file).split(/[\\/]/)[0];
  const headings: DocsPage["headings"] = [];
  const files: string[] = [];
  const parser = new Marked({
    renderer: {
      // "## Title {#id}": the ID is written out, so that a link to it is short and is the same in every language.
      heading({ tokens, depth, text }) {
        const id = text.match(/\{#([\w-]+)\}$/)?.[1];
        if (!id) throw new Error(`${file}: "${text}" needs an ID, such as {#id}`);
        const html = this.parser.parseInline(tokens).replace(/\s*\{#[\w-]+\}$/, "");
        if (depth === 2) headings.push({ id, text: plainText(html) });
        return `<h${depth} id="${id}">${html}</h${depth}>\n`;
      },
      blockquote({ tokens }) {
        return `<div class="note">${this.parser.parse(tokens)}</div>\n`;
      },
      // A wide table scrolls on a phone.
      table(token) {
        const row = (cells: Tokens.TableCell[], tag: string) =>
          `<tr>${cells.map((cell) => `<${tag}>${this.parser.parseInline(cell.tokens)}</${tag}>`).join("")}</tr>`;
        return `<div class="table" tabindex="0"><table><thead>${row(token.header, "th")}</thead><tbody>${token.rows
          .map((cells) => row(cells, "td"))
          .join("")}</tbody></table></div>\n`;
      },
      code({ text }) {
        return `<div class="code"><pre><code>${escapeAttribute(text)}</code></pre><button type="button" data-copy></button></div>\n`;
      },
      // A picture or a silent recording, which stands in a paragraph of its own.
      image({ href, text }) {
        const path = resolve(dirname(file), href);
        if (!existsSync(path)) throw new Error(`${file}: ${href} does not exist`);
        const mark = `%FILE${files.push(path) - 1}%`;
        if (href.endsWith(".mp4")) {
          return `<video src="${mark}" aria-label="${escapeAttribute(text)}" muted loop playsinline controls preload="metadata"></video>`;
        }
        const { width, height } = pictureSize(path);
        return `<img src="${mark}" alt="${escapeAttribute(text)}" width="${width}" height="${height}" loading="lazy">`;
      },
      paragraph({ tokens }) {
        const html = this.parser.parseInline(tokens);
        return tokens.length === 1 && tokens[0].type === "image" ? `<figure>${html}</figure>\n` : `<p>${html}</p>\n`;
      },
      // "/docs/…" leads to the page in the same language.
      link({ href, tokens }) {
        const html = this.parser.parseInline(tokens);
        if (!href.startsWith("/docs")) return `<a href="${href}" target="_blank" rel="noopener">${html}</a>`;
        const [path, id] = href.slice("/docs".length).split("#");
        const target = join(root, locale, `${path || "/index"}.md`);
        if (!existsSync(target)) throw new Error(`${file}: ${href} does not exist`);
        if (id && !readFileSync(target, "utf8").includes(`{#${id}}`)) throw new Error(`${file}: ${href} has no such heading`);
        return `<a href="/${locale}${href}">${html}</a>`;
      },
    },
  });
  const html = parser.parse(body, { async: false });
  // Markdown does not close bold text after a full-width mark that a letter follows.
  if (html.replace(/<code>.*?<\/code>/gs, "").includes("**")) throw new Error(`${file}: a "**" was not understood`);
  const page = { title: field("title"), description: field("description"), headings, html };
  // What comes before the first heading belongs to the page itself.
  const sections = html.split(/(?=<h2 )/).map((part) => {
    const [, id, heading] = part.match(/^<h2 id="([^"]+)">(.*?)<\/h2>/) ?? [];
    return { id, heading: heading && plainText(heading), text: plainText(part.replace(/^<h2.*?<\/h2>/, "")) };
  });
  return { page, sections: sections.filter(({ id, text }) => id || text), files };
}

/**
 * docsPlugin turns the Markdown files of the documentation into modules. The query
 * says which part of a file is needed: "?page" is what the page shows, "?meta" its
 * title and description for the contents, and "?search" its words for the search.
 */
export function docsPlugin(): Plugin {
  return {
    name: "hearth-docs",
    enforce: "pre",
    load(id) {
      const [file, query] = id.split("?");
      if (!file.endsWith(".md") || !query) return;
      this.addWatchFile(file);
      const { page, sections, files } = render(file);
      const { title, description } = page;
      if (query === "meta") return `export default ${JSON.stringify({ title, description } satisfies DocsMeta)}`;
      if (query === "search") return `export default ${JSON.stringify(sections)}`;
      // Vite gives the files their final names.
      const imports = files.map((path, i) => `import file${i} from ${JSON.stringify(`${path}?no-inline`)};`);
      return `${imports.join("\n")}
const page = ${JSON.stringify(page)};
const files = [${files.map((_, i) => `file${i}`).join(", ")}];
page.html = page.html.replace(/%FILE(\\d+)%/g, (_, i) => files[i]);
export default page;`;
    },
  };
}
