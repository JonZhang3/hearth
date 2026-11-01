/** Imports only the Settings shell; section modules load when selected. */
export const loadSettingsPage = () => import('./settings-page');

/** Warms the shell without mounting it or starting its data requests. */
export function scheduleSettingsPreload(target: Window = window): () => void {
  const handle = target.requestIdleCallback(() => {
    void loadSettingsPage().catch(() => undefined);
  });
  return () => target.cancelIdleCallback(handle);
}
