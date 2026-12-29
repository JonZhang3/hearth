import type { DocsSection } from "../contents";

export default import.meta.glob<DocsSection[]>("../zh-CN/**/*.md", {
  query: "?search",
  import: "default",
  eager: true,
});
