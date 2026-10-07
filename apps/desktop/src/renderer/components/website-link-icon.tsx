import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { LinkSquare01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { websiteFaviconResources } from './website-favicon-resource';

/** Shows a shared, decoded favicon or a stable fallback without resetting on message updates. */
export function WebsiteLinkIcon({ href }: { href: string }) {
  let origin: string | undefined;
  try {
    const url = new URL(href);
    if (['http:', 'https:'].includes(url.protocol) && !url.username && !url.password)
      origin = url.origin;
  } catch {
    // Non-website links retain their ordinary link icon.
  }
  const subscribe = useCallback(
    (listener: () => void) => websiteFaviconResources.subscribe(origin, listener),
    [origin],
  );
  const snapshot = useCallback(() => websiteFaviconResources.snapshot(origin), [origin]);
  const src = useSyncExternalStore(subscribe, snapshot, () => undefined);
  useEffect(() => {
    if (origin) void websiteFaviconResources.load(origin);
  }, [origin]);
  return (
    <span className="website-link-icon" aria-hidden="true">
      {src ? (
        <img
          src={src}
          alt=""
          draggable={false}
          onError={() => origin && websiteFaviconResources.fail(origin, src)}
        />
      ) : (
        <HugeiconsIcon icon={LinkSquare01Icon} />
      )}
    </span>
  );
}
