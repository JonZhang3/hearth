import type { DocsSection } from "../contents";

export default import.meta.glob<DocsSection[]>("../en/**/*.md", {
  query: "?search",
  import: "default",
  eager: true,
});
