import {
  Children,
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { websiteTitleResources, bareWebsiteTitleUrl } from './website-title-resource';

/** Enriches only URL labels; author-provided Markdown link text remains authoritative. */
export function WebsiteLinkLabel({
  href,
  children,
  enabled = true,
}: {
  href?: string;
  children: ReactNode;
  enabled?: boolean;
}) {
  const parts = Children.toArray(children);
  const text = parts.every((part) => typeof part === 'string') ? parts.join('') : undefined;
  const url = bareWebsiteTitleUrl(href, text);
  const ref = useRef<HTMLSpanElement>(null);
  const [visible, setVisible] = useState(false);
  const subscribe = useCallback(
    (listener: () => void) => websiteTitleResources.subscribe(url, listener),
    [url],
  );
  const snapshot = useCallback(() => websiteTitleResources.snapshot(url), [url]);
  const state = useSyncExternalStore(subscribe, snapshot, snapshot);
  useEffect(() => {
    const element = ref.current;
    if (!url || !element) return;
    const observer = new IntersectionObserver(([entry]) =>
      setVisible(entry?.isIntersecting ?? false),
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [url]);
  useEffect(() => {
    if (enabled && visible && url) void websiteTitleResources.load(url);
  }, [enabled, visible, url]);
  const title = url ? state.title : undefined;
  const loading = visible && state.loading && !title;
  return (
    <span
      ref={ref}
      className="markdown-inline-link-label"
      title={title ? `${title}\n${href}` : href}
      aria-busy={loading || undefined}
    >
      {title ? (
        <span className="website-link-title">{title}</span>
      ) : (
        <span
          className={loading ? 'website-link-url t-shimmer' : url ? 'website-link-url' : undefined}
        >
          {children}
        </span>
      )}
    </span>
  );
}
