import { useEffect, useRef } from "react";
import { type DocsLocale, type DocsPage, neighbors, pageMeta, pagePath } from "../../docs/contents";
import { texts } from "../../docs/texts";
import { Icon } from "../Icon";

/** How long a button says that it copied, in milliseconds. */
const copiedFor = 1800;

export function DocsArticle(props: { locale: DocsLocale; current: string; page: DocsPage }) {
  const { locale, current, page } = props;
  const { copy, copied, previous, next } = texts[locale];
  const near = neighbors(current);
  const body = useRef<HTMLDivElement>(null);

  // The text is plain HTML, so its buttons and recordings come to life here.
  useEffect(() => {
    const controller = new AbortController();
    for (const button of body.current!.querySelectorAll<HTMLButtonElement>("[data-copy]")) {
      button.textContent = copy;
      button.addEventListener(
        "click",
        async () => {
          await navigator.clipboard.writeText(button.previousElementSibling!.textContent!);
          button.textContent = copied;
          setTimeout(() => (button.textContent = copy), copiedFor);
        },
        { signal: controller.signal },
      );
    }
    // A recording plays while it is in view, unless the reader asked for less motion.
    const player = new IntersectionObserver((entries) => {
      for (const { target, isIntersecting } of entries) {
        const video = target as HTMLVideoElement;
        if (isIntersecting) video.play().catch(() => {});
        else video.pause();
      }
    });
    if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
      for (const video of body.current!.querySelectorAll("video")) player.observe(video);
    }
    return () => {
      controller.abort();
      player.disconnect();
    };
  }, [copy, copied]);

  return (
    <article>
      <h1>{page.title}</h1>
      <p className="lead">{page.description}</p>
      <div ref={body} className="docs-text" dangerouslySetInnerHTML={{ __html: page.html }} />
      <nav className="docs-pager">
        {near.previous !== undefined && (
          <a href={`/${locale}${pagePath(near.previous)}`} rel="prev" aria-label={`${previous}: ${pageMeta(locale, near.previous).title}`}>
            <Icon name="right" />
            {pageMeta(locale, near.previous).title}
          </a>
        )}
        {near.next !== undefined && (
          <a href={`/${locale}${pagePath(near.next)}`} rel="next" aria-label={`${next}: ${pageMeta(locale, near.next).title}`}>
            {pageMeta(locale, near.next).title}
            <Icon name="right" />
          </a>
        )}
      </nav>
    </article>
  );
}
