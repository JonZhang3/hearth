import { useEffect, type ReactNode } from 'react';

import { installNativeScrollbarActivity } from './scrollbar-activity';

/** Tracks transient native scrollbar activity for the lifetime of the application. */
export function ScrollbarProvider({ children }: { children: ReactNode }) {
  useEffect(() => installNativeScrollbarActivity(), []);

  return children;
}
