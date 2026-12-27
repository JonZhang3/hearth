import { useEffect, useState } from "react";

const storageKey = "theme";
/** The first one follows the system, and is the default. */
export const themes = ["system", "light", "dark"] as const;
export type Theme = (typeof themes)[number];

/**
 * themeScript runs in the head of the page, before anything is painted, so that a
 * chosen theme never flashes. The CSS follows the attribute, see styles/base.css.
 */
export const themeScript = `try {
  const theme = localStorage.getItem("${storageKey}");
  if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
} catch {}`;

/** useTheme returns the chosen theme and the function that changes it. */
export function useTheme() {
  const [theme, setTheme] = useState<Theme>("system");
  // The page is the same HTML for everyone, so the choice is only known in the browser.
  useEffect(() => {
    const chosen = document.documentElement.dataset.theme;
    if (chosen) setTheme(chosen as Theme);
  }, []);

  function choose(next: Theme) {
    setTheme(next);
    if (next === "system") delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = next;
    try {
      localStorage.setItem(storageKey, next);
    } catch {
      // Without storage the choice lasts until the page is left.
    }
  }
  return [theme, choose] as const;
}
