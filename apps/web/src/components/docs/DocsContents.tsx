import { useEffect, useRef, useState } from "react";
import { type DocsLocale, type DocsPage, groups, pageMeta, pagePath } from "../../docs/contents";
import { texts } from "../../docs/texts";
import { Icon } from "../Icon";

/** The list of all pages: a column next to the page, and on a phone a line above it that unfolds. */
export function DocsContents({ locale, current }: { locale: DocsLocale; current: string }) {
  const [open, setOpen] = useState(false);
  const list = useRef<HTMLElement>(null);
  const group = groups.find(({ pages }) => (pages as readonly string[]).includes(current))!;

  // The current page can be far down the list.
  useEffect(() => {
    setOpen(false);
    showCurrent(list.current!);
  }, [current]);
  // The page behind the unfolded list stays where it is.
  useEffect(() => {
    document.documentElement.classList.toggle("docs-locked", open);
    if (!open) return;
    showCurrent(list.current!);
    const close = (event: KeyboardEvent) => event.key === "Escape" && setOpen(false);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("keydown", close);
      document.documentElement.classList.remove("docs-locked");
    };
  }, [open]);

  return (
    <div className={open ? "docs-contents open" : "docs-contents"}>
      <button type="button" className="docs-place" aria-expanded={open} onClick={() => setOpen(!open)}>
        <Icon name="menu" />
        <span>{texts[locale].groups[group.id]}</span>
        <span aria-hidden="true">/</span>
        <b>{pageMeta(locale, current).title}</b>
      </button>
      <nav ref={list} aria-label={texts[locale].contents} onClick={() => setOpen(false)}>
        {groups.map(({ id, pages }) => (
          <section key={id}>
            <h2>{texts[locale].groups[id]}</h2>
            {pages.map((page) => (
              <a key={page} href={`/${locale}${pagePath(page)}`} aria-current={page === current ? "page" : undefined}>
                {pageMeta(locale, page).title}
              </a>
            ))}
          </section>
        ))}
      </nav>
    </div>
  );
}

/** showCurrent scrolls the list, and nothing around it, when the current page is out of its view. */
function showCurrent(list: HTMLElement) {
  const link = list.querySelector<HTMLElement>("[aria-current]")!;
  const place = link.getBoundingClientRect().top - list.getBoundingClientRect().top;
  if (place < 0 || place > list.clientHeight - link.clientHeight * 2) {
    list.scrollTop += place - list.clientHeight / 2;
  }
}

/** The headings of the page, with the one that is being read. */
export function OnThisPage({ label, headings }: { label: string; headings: DocsPage["headings"] }) {
  const [current, setCurrent] = useState<string | undefined>(headings[0]?.id);
  useEffect(() => {
    const update = () => {
      const top = (id: string) => document.getElementById(id)!.getBoundingClientRect().top;
      const passed = headings.filter(({ id }) => top(id) < innerHeight / 4);
      const atEnd = scrollY > 0 && Math.ceil(scrollY + innerHeight) >= document.documentElement.scrollHeight;
      // The end of the page keeps the last headings away from the top, so there the one that was clicked counts.
      const clicked = headings.find(({ id }) => `#${id}` === location.hash && top(id) > 0);
      setCurrent((atEnd ? (clicked ?? headings.at(-1)) : (passed.at(-1) ?? headings[0]))?.id);
    };
    update();
    addEventListener("scroll", update, { passive: true });
    return () => removeEventListener("scroll", update);
  }, [headings]);

  return (
    <aside className="docs-headings">
      {headings.length > 1 && (
        <nav aria-label={label}>
          <b>{label}</b>
          {headings.map(({ id, text }) => (
            <a key={id} href={`#${id}`} aria-current={id === current ? "true" : undefined}>
              {text}
            </a>
          ))}
        </nav>
      )}
    </aside>
  );
}
