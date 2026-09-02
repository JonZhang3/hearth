import { describe, expect, test } from "bun:test";
import { resolveTheme } from "../src/renderer/theme/theme-state";

describe("desktop theme resolution", () => {
  test("keeps explicit light and dark choices independent of the system", () => {
    expect(resolveTheme("light", true)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
  });

  test("resolves system theme from the active media query", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
  });
});
